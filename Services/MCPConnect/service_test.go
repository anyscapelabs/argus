package MCPConnect

import (
	"testing"

	"github.com/anyscapelabs/argus/Services/Integrations"
)

func TestComposioToolkitUsesCatalogSlugNotLabel(t *testing.T) {
	item := Integrations.Item{ID: "googlecalendar", Name: "Google Calendar"}
	if got := composioToolkit(item, "Google Calendar"); got != "googlecalendar" {
		t.Fatalf("got %q, want catalog slug", got)
	}
	if got := composioToolkit(Integrations.Item{}, "Gmail"); got != "Gmail" {
		t.Fatalf("fallback label lost: %q", got)
	}
}
