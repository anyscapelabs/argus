package Learning

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/anyscapelabs/argus/Storage"
)

func TestStalledRunTeachesTheNextOne(t *testing.T) {
	db, err := Storage.Open(filepath.Join(t.TempDir(), "argus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	RecordOutcome(db, Storage.AgentRunMetric{
		RunID: "run_1", AgentID: "default", Status: "stopped_repeating",
		FailingTools: "create_responsibility,create_responsibility,reflect",
	})
	if prompt := GuardrailsPrompt(db, "default", 6); !strings.Contains(prompt, "create_responsibility") {
		t.Fatalf("guardrail was not rendered: %q", prompt)
	}
	// The same pattern must strengthen one row, not pile up duplicates.
	RecordOutcome(db, Storage.AgentRunMetric{
		RunID: "run_2", AgentID: "default", Status: "stopped_no_progress",
		FailingTools: "reflect,create_responsibility",
	})
	rows, err := db.ListRunGuardrails("default", 6)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Hits != 2 {
		t.Fatalf("expected one reinforced guardrail, got %+v", rows)
	}
}

func TestSuccessfulRunAddsNoGuardrail(t *testing.T) {
	db, err := Storage.Open(filepath.Join(t.TempDir(), "argus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	RecordOutcome(db, Storage.AgentRunMetric{
		RunID: "run_1", AgentID: "default", Status: "completed",
		FailingTools: "gmail__search",
	})
	if prompt := GuardrailsPrompt(db, "default", 6); prompt != "" {
		t.Fatalf("success should not teach a dead end: %q", prompt)
	}
}
