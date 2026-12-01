package provider

import (
	"strings"
	"time"

	"argus-code/internal/config"
)

func Build(m config.Model, p config.Provider) Provider {
	providerName := m.Provider
	if providerName == "" {
		providerName = p.Name
	}
	kind := p.Type
	if kind == "" {
		kind = providerName
	}
	kind = strings.ToLower(kind)
	apiKey := m.ResolveAPIKey()
	if apiKey == "" {
		apiKey = p.ResolveAPIKey()
	}
	baseURL := m.BaseURL
	if baseURL == "" {
		baseURL = p.BaseURL
	}
	headers := m.Headers
	if headers == nil {
		headers = p.Headers
	}
	timeout := time.Duration(p.Timeout) * time.Second
	if p.MaxRetries == 0 {
		p.MaxRetries = 3
	}

	switch kind {
	case "anthropic":
		a := NewAnthropic(apiKey, baseURL, headers, timeout)
		a.MaxRetry = p.MaxRetries
		return a
	case "ollama":
		o := NewOllama(apiKey, baseURL, headers, timeout, m.ContextWindow)
		return o
	case "mock":
		return NewMock(providerName)
	default:
		o := NewOpenAICompatible(providerName, apiKey, baseURL, headers, timeout)
		o.MaxRetry = p.MaxRetries
		o.Org = p.Org
		if kind == "openai" && baseURL == "" {
			o.BaseURL = "https://api.openai.com/v1"
		}
		return o
	}
}
