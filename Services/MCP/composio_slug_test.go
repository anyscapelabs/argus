package MCP

import "testing"

func TestComposioSlugMapsCatalogIDs(t *testing.T) {
	cases := map[string]string{
		"google-calendar": "googlecalendar",
		"google_drive":    "googledrive",
		"google-sheets":   "googlesheets",
		"gmail":           "gmail",
		"googlecalendar":  "googlecalendar",
		"microsoft_teams": "microsoft_teams",
	}
	for in, want := range cases {
		if got := composioSlug(in); got != want {
			t.Errorf("composioSlug(%q) = %q, want %q", in, got, want)
		}
	}
}
