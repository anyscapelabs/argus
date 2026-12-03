package MCP

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const composioToolCacheTTL = 5 * time.Minute

// Composio is a tool source backed by the router's Composio proxy. Tool
// discovery and execution stay on the device's service key; no OAuth tokens
// or app credentials are held here.
type Composio struct {
	base     string
	key      string
	cacheDir string
	http     *http.Client

	mu       sync.Mutex
	tools    []RemoteTool
	cachedAt time.Time
}

func NewComposio(base, key, cacheDir string) *Composio {
	return &Composio{
		base:     strings.TrimRight(base, "/"),
		key:      key,
		cacheDir: cacheDir,
		http:     &http.Client{Timeout: 60 * time.Second},
	}
}

func (c *Composio) Tools(ctx context.Context) []RemoteTool {
	c.mu.Lock()
	if c.tools != nil && time.Since(c.cachedAt) < composioToolCacheTTL {
		tools := c.tools
		c.mu.Unlock()
		return tools
	}
	c.mu.Unlock()

	if cached, ok := c.loadToolCache(); ok {
		c.mu.Lock()
		c.tools = cached
		c.cachedAt = time.Now()
		c.mu.Unlock()
		return cached
	}

	var response struct {
		Tools []RemoteTool `json:"tools"`
	}
	if err := c.request(ctx, http.MethodGet, "/v1/composio/tools", nil, &response); err != nil {
		return nil
	}
	c.mu.Lock()
	c.tools = response.Tools
	c.cachedAt = time.Now()
	c.mu.Unlock()
	c.saveToolCache(response.Tools)
	return response.Tools
}

// InvalidateTools drops both the in-memory and on-disk tool lists. Composio's
// tool set changes when a toolkit is connected; without this the next discovery
// call keeps returning the pre-connection catalog for up to 24 hours.
func (c *Composio) InvalidateTools() {
	c.mu.Lock()
	c.tools = nil
	c.cachedAt = time.Time{}
	c.mu.Unlock()
	if c.cacheDir != "" {
		_ = os.Remove(c.toolCachePath())
	}
}

func (c *Composio) toolCachePath() string {
	return filepath.Join(c.cacheDir, "composio-tools.json")
}

func (c *Composio) loadToolCache() ([]RemoteTool, bool) {
	if c.cacheDir == "" {
		return nil, false
	}
	body, err := os.ReadFile(c.toolCachePath())
	if err != nil || time.Since(modTime(c.toolCachePath())) > 24*time.Hour {
		return nil, false
	}
	var cached struct {
		Tools []RemoteTool `json:"tools"`
	}
	if json.Unmarshal(body, &cached) != nil || len(cached.Tools) == 0 {
		return nil, false
	}
	return cached.Tools, true
}

func (c *Composio) saveToolCache(tools []RemoteTool) {
	if c.cacheDir == "" || len(tools) == 0 {
		return
	}
	if err := os.MkdirAll(c.cacheDir, 0o700); err != nil {
		return
	}
	body, err := json.Marshal(struct {
		Tools []RemoteTool `json:"tools"`
	}{Tools: tools})
	if err != nil {
		return
	}
	tmp := c.toolCachePath() + ".tmp"
	if os.WriteFile(tmp, body, 0o600) == nil {
		_ = os.Rename(tmp, c.toolCachePath())
	}
}

func modTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

func (c *Composio) ConnectLink(ctx context.Context, toolkit string) (string, error) {
	var response struct {
		RedirectURL string `json:"redirect_url"`
	}
	body := map[string]string{"toolkit": composioSlug(toolkit)}
	if err := c.request(ctx, http.MethodPost, "/v1/composio/connect", body, &response); err != nil {
		return "", err
	}
	if !strings.HasPrefix(response.RedirectURL, "https://") {
		return "", fmt.Errorf("Composio returned an invalid connection URL")
	}
	return response.RedirectURL, nil
}

func (c *Composio) Connected(ctx context.Context, toolkit string) (bool, error) {
	var response struct {
		Toolkits []string `json:"toolkits"`
	}
	if err := c.request(ctx, http.MethodGet, "/v1/composio/connections", nil, &response); err != nil {
		return false, err
	}
	want := composioSlug(toolkit)
	for _, slug := range response.Toolkits {
		if composioSlug(slug) == want {
			return true, nil
		}
	}
	return false, nil
}

// composioSlug resolves the toolkit slug Composio expects. Catalog ids are
// hyphenated ("google-calendar") while Composio's Google toolkits are
// concatenated ("googlecalendar"); the toolkit endpoint answers 404/502 for a
// wrong slug and the connection poll never matches. Ids that are already a
// slug (including underscores other toolkits legitimately use) pass through.
func composioSlug(value string) string {
	v := strings.ToLower(strings.TrimSpace(value))
	switch v {
	case "google-calendar", "google_calendar":
		return "googlecalendar"
	case "google-drive", "google_drive":
		return "googledrive"
	case "google-docs", "google_docs":
		return "googledocs"
	case "google-sheets", "google_sheets":
		return "googlesheets"
	case "google-tasks", "google_tasks":
		return "googletasks"
	case "google-slides", "google_slides":
		return "googleslides"
	}
	if strings.Contains(v, "-") {
		return strings.ReplaceAll(v, "-", "")
	}
	return v
}

func OpenBrowser(u string) error { return openBrowser(u) }

func (c *Composio) CallTool(ctx context.Context, name, argsJSON string) (string, error) {
	var arguments json.RawMessage = json.RawMessage("{}")
	if strings.TrimSpace(argsJSON) != "" {
		arguments = json.RawMessage(argsJSON)
	}
	body := map[string]any{"tool_slug": name, "arguments": arguments}
	var result struct {
		Data       json.RawMessage `json:"data"`
		Error      string          `json:"error"`
		Successful *bool           `json:"successful"`
	}
	if err := c.request(ctx, http.MethodPost, "/v1/composio/execute", body, &result); err != nil {
		return "", err
	}
	if result.Error != "" {
		return "", fmt.Errorf("%s", result.Error)
	}
	if result.Successful != nil && !*result.Successful {
		return "", fmt.Errorf("Composio tool %s did not succeed", name)
	}
	if len(result.Data) == 0 {
		return "{}", nil
	}
	return string(result.Data), nil
}

// ComposioEvent is one trigger delivery drained from the router.
type ComposioEvent struct {
	ID          string          `json:"id"`
	TriggerSlug string          `json:"trigger_slug"`
	UserID      string          `json:"user_id"`
	CreatedAtMs int64           `json:"created_at_ms"`
	Payload     json.RawMessage `json:"payload"`
}

func (c *Composio) Events(ctx context.Context, since int64) ([]ComposioEvent, error) {
	var response struct {
		Events []ComposioEvent `json:"events"`
	}
	path := fmt.Sprintf("/v1/composio/events?since=%d", since)
	if err := c.request(ctx, http.MethodGet, path, nil, &response); err != nil {
		return nil, err
	}
	return response.Events, nil
}

func (c *Composio) UpsertTrigger(ctx context.Context, slug, connectedAccountID string) (string, error) {
	body := map[string]string{"slug": slug}
	if connectedAccountID != "" {
		body["connected_account_id"] = connectedAccountID
	}
	// Composio answers with trigger_id (not id); accept both so a proxy change
	// or an older response shape still resolves the instance.
	var response struct {
		ID        string `json:"id"`
		TriggerID string `json:"trigger_id"`
	}
	if err := c.request(ctx, http.MethodPost, "/v1/composio/triggers", body, &response); err != nil {
		return "", err
	}
	if response.TriggerID != "" {
		return response.TriggerID, nil
	}
	return response.ID, nil
}

func (c *Composio) ListTriggers(ctx context.Context) ([]map[string]any, error) {
	var response struct {
		Triggers []map[string]any `json:"triggers"`
	}
	if err := c.request(ctx, http.MethodGet, "/v1/composio/triggers", nil, &response); err != nil {
		return nil, err
	}
	return response.Triggers, nil
}

func (c *Composio) DeleteTrigger(ctx context.Context, id string) error {
	return c.request(ctx, http.MethodDelete, "/v1/composio/triggers/"+url.PathEscape(id), nil, nil)
}

func (c *Composio) request(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(payload, &failure)
		if failure.Error == "" {
			failure.Error = string(payload)
		}
		return fmt.Errorf("composio proxy returned %d: %s", resp.StatusCode, failure.Error)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(payload, out)
}
