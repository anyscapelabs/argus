package Integrations

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultCatalogIncludesProactiveConnectors(t *testing.T) {
	catalog, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"cloudflare":    false,
		"context7":      false,
		"google-slides": false,
		"atlassian":     false,
		"sentry":        false,
	}
	seen := map[string]bool{}
	for _, item := range catalog.Items() {
		if seen[item.ID] {
			t.Errorf("duplicate integration id %q", item.ID)
		}
		seen[item.ID] = true
		if _, ok := want[item.ID]; ok {
			want[item.ID] = true
			if item.URL == "" || item.Icon == "" {
				t.Errorf("integration %q is incomplete: %+v", item.ID, item)
			}
		}
	}
	for id, found := range want {
		if !found {
			t.Errorf("missing proactive integration %q", id)
		}
	}
}

func TestRefreshReplacesCatalogAndPersistsCache(t *testing.T) {
	cat, err := Default()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"version":1,"integrations":[{"id":"example","name":"Example","description":"","icon":"https://cdn.example.test/example.png","url":"https://mcp.example.test","oauth":{"mode":"dynamic"}}]}`))
	}))
	defer server.Close()
	dir := t.TempDir()
	if err := cat.Refresh(context.Background(), server.URL, "test-key", dir); err != nil {
		t.Fatal(err)
	}
	if _, ok := cat.Get("example"); !ok {
		t.Fatal("remote registry was not installed")
	}
	if _, err := os.Stat(filepath.Join(dir, "integrations.json")); err != nil {
		t.Fatalf("cache not written: %v", err)
	}
}

func TestLoadCachedFallsBackToEmbeddedCatalog(t *testing.T) {
	cat, err := LoadCached(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cat.Get("gmail"); !ok {
		t.Fatal("embedded fallback was not retained")
	}
}

func TestNormalizeForcesComposioAndDedupes(t *testing.T) {
	items := []Item{
		{ID: "google-calendar", Name: "Google Calendar", URL: "u", Icon: "i", OAuth: OAuth{Mode: "google"}},
		{ID: "googlecalendar", Name: "Google Calendar", URL: "u", Icon: "i", OAuth: OAuth{Mode: "composio"}},
		{ID: "gmail", Name: "Gmail", URL: "u", Icon: "i", OAuth: OAuth{Mode: "composio"}},
	}
	out := normalize(items)
	if len(out) != 2 {
		t.Fatalf("got %d items, want deduped 2: %+v", len(out), out)
	}
	if out[0].ID != "google-calendar" || out[0].OAuth.Mode != "composio" {
		t.Fatalf("embedded entry not forced to Composio: %+v", out[0])
	}
}
