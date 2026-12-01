package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

type Ollama struct {
	*OpenAICompatible
	NativeBase string
	NumCtx     int
}

func NewOllama(apiKey, baseURL string, headers map[string]string, timeout time.Duration, numCtx int) *Ollama {
	host := baseURL
	if host == "" {
		host = os.Getenv("OLLAMA_HOST")
	}
	if host == "" {
		host = "http://127.0.0.1:11434"
	}
	if !strings.HasPrefix(host, "http://") && !strings.HasPrefix(host, "https://") {
		host = "http://" + host
	}
	host = strings.TrimRight(host, "/")
	v1 := host
	if !strings.HasSuffix(v1, "/v1") {
		v1 = host + "/v1"
	}
	if apiKey == "" {
		apiKey = "ollama"
	}
	native := strings.TrimSuffix(v1, "/v1")
	if numCtx <= 0 {
		numCtx = envInt("OLLAMA_CONTEXT_LENGTH", 0)
	}
	return &Ollama{
		OpenAICompatible: NewOpenAICompatible("ollama", apiKey, v1, headers, timeout),
		NativeBase:       native,
		NumCtx:           numCtx,
	}
}

func envInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	var n int
	for _, c := range v {
		if c < '0' || c > '9' {
			return def
		}
		n = n*10 + int(c-'0')
	}
	if n == 0 {
		return def
	}
	return n
}

func (o *Ollama) Name() string { return "ollama" }

func (o *Ollama) Capabilities(model string) Capabilities {
	return Capabilities{Tools: o.modelSupportsTools(model), Vision: false, Streaming: true, ContextWindow: o.contextWindow(model)}
}

func (o *Ollama) contextWindow(model string) int {
	if o.NumCtx > 0 {
		return o.NumCtx
	}
	return 8192
}

func (o *Ollama) modelSupportsTools(model string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.NativeBase+"/api/show", strings.NewReader(`{"model":`+jsonString(model)+`}`))
	if err != nil {
		return true
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return true
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 65536))
	low := strings.ToLower(string(data))
	if strings.Contains(low, "tool") || strings.Contains(low, "function") {
		return true
	}
	return true
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func (o *Ollama) ListModels(ctx context.Context) ([]ModelInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.NativeBase+"/api/tags", nil)
	if err != nil {
		return nil, err
	}
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return o.OpenAICompatible.ListModels(ctx)
	}
	var payload struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	var out []ModelInfo
	for _, m := range payload.Models {
		out = append(out, ModelInfo{ID: m.Name, Provider: "ollama", Capabilities: o.Capabilities(m.Name)})
	}
	return out, nil
}

func (o *Ollama) Available(ctx context.Context) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.NativeBase+"/api/version", nil)
	if err != nil {
		return false
	}
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}
