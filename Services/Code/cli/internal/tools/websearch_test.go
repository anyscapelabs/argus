package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebSearchUsesArgusRouterAndServiceKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/search" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer asp_live_test" {
			t.Fatalf("authorization = %q", got)
		}
		var input map[string]any
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Fatal(err)
		}
		if input["query"] != "Argus Code" || input["max_results"] != float64(3) {
			t.Fatalf("unexpected payload: %#v", input)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{
			"title": "Argus", "url": "https://argus.example", "snippet": "result",
		}}})
	}))
	defer server.Close()

	result, err := (WebSearch{}).Run(context.Background(), json.RawMessage(`{"query":"Argus Code","num_results":3}`), &Context{
		RouterURL: server.URL + "/v1", ServiceKey: "asp_live_test",
	})
	if err != nil || result.IsError || !strings.Contains(result.Content, "https://argus.example") {
		t.Fatalf("unexpected result: %#v, err=%v", result, err)
	}
}

func TestWebSearchDoesNotReadThirdPartyEnvironmentKey(t *testing.T) {
	t.Setenv("EXA_API_KEY", "must-not-be-used")
	result, err := (WebSearch{}).Run(context.Background(), json.RawMessage(`{"query":"Argus"}`), &Context{})
	if err != nil || !result.IsError || !strings.Contains(result.Content, "Argus Agent") {
		t.Fatalf("unexpected result: %#v, err=%v", result, err)
	}
}
