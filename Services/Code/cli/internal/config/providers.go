package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"argus-code/internal/secrets"
)

const SchemaVersion = 1

type Capabilities struct {
	Tools         bool `json:"tools"`
	Vision        bool `json:"vision"`
	Streaming     bool `json:"streaming"`
	Reasoning     bool `json:"reasoning"`
	ContextWindow int  `json:"context_window,omitempty"`
}

type Model struct {
	ID              string            `json:"id"`
	Provider        string            `json:"provider"`
	APIKey          string            `json:"api_key,omitempty"`
	APIKeyEnv       string            `json:"api_key_env,omitempty"`
	BaseURL         string            `json:"base_url,omitempty"`
	Headers         map[string]string `json:"headers,omitempty"`
	ContextWindow   int               `json:"context_window,omitempty"`
	MaxOutputTokens int               `json:"max_output_tokens,omitempty"`
	Temperature     *float64          `json:"temperature,omitempty"`
	Capabilities    Capabilities      `json:"capabilities,omitempty"`
	Pricing         *Pricing          `json:"pricing,omitempty"`
}

type Pricing struct {
	InputPerMillion  float64 `json:"input_per_million,omitempty"`
	OutputPerMillion float64 `json:"output_per_million,omitempty"`
}

type Provider struct {
	Name       string            `json:"name"`
	Type       string            `json:"type"`
	APIKey     string            `json:"api_key,omitempty"`
	APIKeyEnv  string            `json:"api_key_env,omitempty"`
	BaseURL    string            `json:"base_url,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	Org        string            `json:"organization,omitempty"`
	APIVersion string            `json:"api_version,omitempty"`
	Timeout    int               `json:"timeout_seconds,omitempty"`
	MaxRetries int               `json:"max_retries,omitempty"`
	Models     []Model           `json:"models,omitempty"`
}

type ProvidersConfig struct {
	Version      int        `json:"version"`
	DefaultModel string     `json:"default_model,omitempty"`
	StrictEnv    bool       `json:"strict_env_secrets,omitempty"`
	Providers    []Provider `json:"providers,omitempty"`
	Models       []Model    `json:"models,omitempty"`
}

func (c *ProvidersConfig) FlattenModels() []Model {
	var out []Model
	for _, p := range c.Providers {
		for _, m := range p.Models {
			if m.Provider == "" {
				m.Provider = p.Name
			}
			if m.BaseURL == "" {
				m.BaseURL = p.BaseURL
			}
			if m.APIKey == "" {
				m.APIKey = p.APIKey
			}
			if m.APIKeyEnv == "" {
				m.APIKeyEnv = p.APIKeyEnv
			}
			if m.Headers == nil && p.Headers != nil {
				m.Headers = p.Headers
			}
			out = append(out, m)
		}
	}
	out = append(out, c.Models...)
	return out
}

func (c *ProvidersConfig) FindModel(id string) (Model, Provider, bool) {
	if id == "" {
		id = c.DefaultModel
	}
	id = strings.TrimSpace(id)
	for _, p := range c.Providers {
		for _, m := range p.Models {
			if m.ID == id || providerRef(p.Name, m.ID) == id || providerRef(m.Provider, m.ID) == id {
				if m.Provider == "" {
					m.Provider = p.Name
				}
				if m.BaseURL == "" {
					m.BaseURL = p.BaseURL
				}
				if m.APIKey == "" {
					m.APIKey = p.APIKey
				}
				if m.APIKeyEnv == "" {
					m.APIKeyEnv = p.APIKeyEnv
				}
				if m.Headers == nil {
					m.Headers = p.Headers
				}
				return m, p, true
			}
		}
	}
	for _, m := range c.Models {
		if m.ID == id || providerRef(m.Provider, m.ID) == id {
			var p Provider
			p.Name = m.Provider
			p.Type = m.Provider
			p.BaseURL = m.BaseURL
			p.APIKey = m.APIKey
			p.APIKeyEnv = m.APIKeyEnv
			p.Headers = m.Headers
			return m, p, true
		}
	}
	return Model{}, Provider{}, false
}

func providerRef(provider, id string) string {
	if provider == "" {
		return id
	}
	return provider + "/" + id
}

func (m Model) ResolveAPIKey() string {
	if m.APIKeyEnv != "" {
		return secrets.Get(m.APIKeyEnv)
	}
	return secrets.Resolve(m.APIKey)
}

func (p Provider) ResolveAPIKey() string {
	if p.APIKeyEnv != "" {
		return secrets.Get(p.APIKeyEnv)
	}
	return secrets.Resolve(p.APIKey)
}

func ConfigPaths(projectRoot string) []string {
	var paths []string
	if env := secrets.Get("ARGUS_PROVIDERS_CONFIG"); env != "" {
		paths = append(paths, env)
	}
	if projectRoot != "" {
		paths = append(paths, filepath.Join(projectRoot, ".argus", "providers.json"))
		paths = append(paths, filepath.Join(projectRoot, "providers.json"))
	}
	paths = append(paths, filepath.Join(secrets.ArgusHome(), "providers.json"))
	return paths
}

func LoadProviders(projectRoot string) (*ProvidersConfig, error) {
	merged := &ProvidersConfig{Version: SchemaVersion}
	found := false
	for _, path := range ConfigPaths(projectRoot) {
		data, err := os.ReadFile(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		var layer ProvidersConfig
		if err := json.Unmarshal(data, &layer); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		mergeLayer(merged, &layer)
		found = true
	}
	if !found {
		if envModel := secrets.Get("ARGUS_MODEL"); envModel != "" {
			merged.DefaultModel = envModel
		}
	}
	if merged.Version == 0 {
		merged.Version = SchemaVersion
	}
	if secrets.StrictEnv() {
		merged.StrictEnv = true
	}
	if err := merged.Validate(); err != nil {
		return nil, err
	}
	return merged, nil
}

// RouterConfig creates the transient provider configuration used by the
// desktop bundle. Credentials are supplied over the parent process' stdin and
// live only in memory; this intentionally never reads an environment variable
// or writes a provider file.
func RouterConfig(baseURL, key string) (*ProvidersConfig, bool) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	key = strings.TrimSpace(key)
	if baseURL == "" || key == "" {
		return nil, false
	}
	const providerName = "argus-router"
	const modelID = "argus/auto"
	return &ProvidersConfig{
		Version:      SchemaVersion,
		DefaultModel: providerRef(providerName, modelID),
		Providers: []Provider{{
			Name:    providerName,
			Type:    "openai",
			BaseURL: baseURL,
			APIKey:  key,
			Headers: map[string]string{"X-Argus-Workload": "coding"},
			Models:  []Model{{ID: modelID}},
		}},
	}, true
}

func mergeLayer(dst, src *ProvidersConfig) {
	if src.Version != 0 {
		dst.Version = src.Version
	}
	if src.DefaultModel != "" {
		dst.DefaultModel = src.DefaultModel
	}
	if src.StrictEnv {
		dst.StrictEnv = true
	}
	for _, p := range src.Providers {
		if p.Type == "" {
			p.Type = p.Name
		}
		dst.Providers = append(dst.Providers, p)
	}
	dst.Models = append(dst.Models, src.Models...)
}

func parse(data string) (*ProvidersConfig, error) {
	var c ProvidersConfig
	if err := json.Unmarshal([]byte(data), &c); err != nil {
		return nil, err
	}
	return &c, nil
}

func (c *ProvidersConfig) Validate() error {
	seen := map[string]bool{}
	for i, p := range c.Providers {
		if p.Name == "" {
			return fmt.Errorf("providers[%d]: name is required", i)
		}
		if p.Type == "" {
			c.Providers[i].Type = p.Name
		}
	}
	for _, m := range c.FlattenModels() {
		if m.ID == "" {
			return fmt.Errorf("model id is required")
		}
		if m.Provider == "" {
			return fmt.Errorf("model %q: provider is required", m.ID)
		}
		key := providerRef(m.Provider, m.ID)
		if seen[key] {
			return fmt.Errorf("duplicate model %q", key)
		}
		seen[key] = true
		if c.StrictEnv {
			if m.APIKey != "" && !secrets.IsEnvReference(m.APIKey) && !isOllama(m.Provider) {
				return fmt.Errorf("model %q: literal api_key not allowed with strict_env_secrets; use ${ENV} or .env", m.ID)
			}
		}
	}
	return nil
}

func isOllama(provider string) bool { return strings.EqualFold(provider, "ollama") }

func (c *ProvidersConfig) ListModelIDs() []string {
	var ids []string
	for _, m := range c.FlattenModels() {
		ids = append(ids, providerRef(m.Provider, m.ID))
	}
	sort.Strings(ids)
	return ids
}
