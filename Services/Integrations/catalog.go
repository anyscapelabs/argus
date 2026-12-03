package Integrations

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

//go:embed data/catalog.json
var raw []byte

type OAuth struct {
	Mode   string   `json:"mode"` // google | dynamic
	Scopes []string `json:"scopes"`
	// ProbeTool is a read-only tool with no required arguments. Remote Google
	// MCP endpoints answer initialize and tools/list without credentials, so a
	// tool call is the only request that returns the 401 challenge which starts
	// the browser sign-in.
	ProbeTool string `json:"probeTool,omitempty"`
}

type Item struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Icon        string   `json:"icon"`
	URL         string   `json:"url,omitempty"`
	OAuth       OAuth    `json:"oauth"`
	Type        string   `json:"type,omitempty"`
	ConfigPath  string   `json:"configPath,omitempty"`
	Enabled     bool     `json:"enabled,omitempty"`
	Category    string   `json:"category,omitempty"`
	Tools       []string `json:"tools,omitempty"`
}

type Catalog struct {
	mu    sync.RWMutex
	items []Item
}

func Default() (*Catalog, error) {
	var items []Item
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	return &Catalog{items: normalize(items)}, nil
}

// googleConnectorIDs are the desktop connectors that were previously wired to
// Google's first-party MCP servers with a bundled OAuth desktop client. The
// desktop app no longer ships or accepts a Google OAuth client id; Composio
// owns those sign-ins now.
var googleConnectorIDs = map[string]bool{
	"gmail": true, "google-calendar": true, "google-drive": true,
	"google-docs": true, "google-sheets": true, "google-tasks": true,
	"google-slides": true,
}

// normalize makes Composio the only OAuth path for Google connectors, even if
// an older router registry or a cached catalog still says mode "google". This
// guarantees a stale registry can never make the desktop app demand a Google
// OAuth client again.
func normalize(items []Item) []Item {
	seen := make(map[string]bool, len(items))
	out := items[:0]
	for i := range items {
		if items[i].OAuth.Mode == "google" || googleConnectorIDs[items[i].ID] {
			items[i].OAuth.Mode = "composio"
			items[i].OAuth.Scopes = nil
			items[i].OAuth.ProbeTool = ""
		}
		// The router appends Composio toolkits under their own slug
		// ("googlecalendar") while the embedded catalog keeps its stable ids
		// ("google-calendar"). Both describe the same app; keeping both would
		// offer two connectors and let the agent pick the stale one. Collapse
		// them onto the first entry, which is the embedded one with its icon and
		// category.
		key := items[i].ID
		if items[i].OAuth.Mode == "composio" {
			key = composioKey(items[i].ID)
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		out = append(out, items[i])
	}
	return out
}

// composioKey maps a connector id to the toolkit slug Composio uses, so the
// embedded "google-calendar" and the registry's "googlecalendar" are one app.
func composioKey(id string) string {
	switch v := strings.ToLower(strings.TrimSpace(id)); v {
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
	default:
		return strings.ReplaceAll(v, "-", "")
	}
}

// LoadCached starts from the embedded catalog, then replaces it with the last
// verified router response when available. It is intentionally tolerant of a
// broken or unavailable cache: integrations must remain usable offline.
func LoadCached(cacheDir string) (*Catalog, error) {
	cat, err := Default()
	if err != nil {
		return nil, err
	}
	body, err := os.ReadFile(cachePath(cacheDir))
	if err != nil {
		return cat, nil
	}
	var cached registryResponse
	if json.Unmarshal(body, &cached) == nil && valid(cached.Integrations) {
		cat.replace(cached.Integrations)
	}
	return cat, nil
}

type registryResponse struct {
	Version      int    `json:"version"`
	Integrations []Item `json:"integrations"`
}

func cachePath(cacheDir string) string { return filepath.Join(cacheDir, "integrations.json") }

// Refresh fetches the router-owned registry using the desktop service key.
// The current catalog remains intact on every error, so existing connections
// continue to restore from their locally stored server IDs and OAuth tokens.
func (c *Catalog) Refresh(ctx context.Context, endpoint, key, cacheDir string) error {
	if endpoint == "" || key == "" {
		return fmt.Errorf("integration registry is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("integration registry returned %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	var remote registryResponse
	if err := json.Unmarshal(body, &remote); err != nil {
		return err
	}
	if remote.Version < 1 || !valid(remote.Integrations) {
		return fmt.Errorf("integration registry response is invalid")
	}
	c.replace(remote.Integrations)
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(cachePath(cacheDir), body, 0o600)
}

func valid(items []Item) bool {
	if len(items) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, item := range items {
		if item.ID == "" || item.Name == "" || item.URL == "" || item.Icon == "" || seen[item.ID] {
			return false
		}
		seen[item.ID] = true
	}
	return true
}

func (c *Catalog) replace(items []Item) {
	items = normalize(items)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = append([]Item(nil), items...)
}

// LoadFromDefault loads from the default locations (legacy compatibility).
func LoadFromDefault() (*Catalog, error) {
	return Default()
}

// Load loads the integrations catalog from a JSON file (legacy compatibility).
func Load(path string) (*Catalog, error) {
	return Default()
}

func (c *Catalog) Items() []Item {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Item, len(c.items))
	copy(out, c.items)
	return out
}

func (c *Catalog) IDs() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]string, 0, len(c.items))
	for _, it := range c.items {
		out = append(out, it.ID)
	}
	return out
}

func (c *Catalog) Get(id string) (Item, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, it := range c.items {
		if it.ID == id {
			return it, true
		}
	}
	return Item{}, false
}

func (c *Catalog) Save(path string) error {
	return nil
}

const refreshTimeout = 15 * time.Second
