package config

import "testing"

func TestParseProviders(t *testing.T) {
	json := `{"version":1,"default_model":"anthropic/claude-sonnet-4-6","models":[{"id":"claude-sonnet-4-6","provider":"anthropic","api_key":"${ANTHROPIC_API_KEY}"}]}`
	c, err := parse(json)
	if err != nil {
		t.Fatal(err)
	}
	m, _, ok := c.FindModel("claude-sonnet-4-6")
	if !ok {
		t.Fatal("model not found")
	}
	if m.Provider != "anthropic" {
		t.Fatalf("provider %q", m.Provider)
	}
	if !isOllama("ollama") {
		t.Fatal("ollama")
	}
}

func TestRouterConfigUsesDesktopServiceKeyWithoutFiles(t *testing.T) {
	c, ok := RouterConfig("https://router.example/v1", "asp_live_test")
	if !ok {
		t.Fatal("router config was not created")
	}
	m, p, ok := c.FindModel("argus-router/argus/auto")
	if !ok {
		t.Fatal("router auto model not found")
	}
	if p.Type != "openai" || m.BaseURL != "https://router.example/v1" || m.ResolveAPIKey() != "asp_live_test" {
		t.Fatalf("unexpected router model: %#v provider: %#v", m, p)
	}
	if got := m.Headers["X-Argus-Workload"]; got != "coding" {
		t.Fatalf("coding workload header = %q", got)
	}
}
