// Package Learning closes the agent harness's feedback loop: it turns a run's
// outcome into a guardrail the next run can read, without a model call or any
// new cost. The older harness only wrote agent_run_metrics and never read it;
// a run that died as "repeating" taught nothing to the run after it.
package Learning

import (
	"context"
	"database/sql"
	"log"
	"strings"
	"time"

	"github.com/anyscapelabs/argus/Storage"
)

const (
	// guardrailTTL is how long a lesson survives without being reinforced.
	guardrailTTL = 30 * 24 * time.Hour
	// consolidateInterval bounds the background prune work.
	consolidateInterval = time.Hour
	// maxGuardrailChars keeps one lesson inside a single prompt line.
	maxGuardrailChars = 220
)

// RecordOutcome persists a run metric and, when the run ended badly, derives
// one compact guardrail from the tools that actually failed. A successful run
// adds no guardrail: only evidence of a dead end becomes a rule.
func RecordOutcome(db *Storage.DB, metric Storage.AgentRunMetric) {
	if db == nil {
		return
	}
	metric.FailingTools = Storage.ParseFailingTools(metric.FailingTools)
	if err := Storage.RecordAgentRunMetric(db.SQL(), metric); err != nil {
		log.Printf("learning: run outcome not recorded: %v", err)
	}
	if !stalled(metric.Status) || metric.FailingTools == "" {
		return
	}
	lesson := buildLesson(metric.Status, metric.FailingTools)
	if err := db.UpsertRunGuardrail(metric.AgentID, metric.FailingTools, lesson); err != nil {
		log.Printf("learning: guardrail not saved: %v", err)
	}
}

func stalled(status string) bool {
	switch status {
	case "stopped_repeating", "stopped_no_progress", "stopped_call_budget", "stopped_rate_limited", "failed", "deadline":
		return true
	}
	return false
}

func buildLesson(status, tools string) string {
	reason := map[string]string{
		"stopped_repeating":    "kept issuing the same call set",
		"stopped_no_progress":  "only produced failing tool results",
		"stopped_call_budget":  "spent the whole call budget",
		"stopped_rate_limited": "hit a provider quota twice",
		"failed":               "failed",
		"deadline":             "ran out of time",
	}[status]
	if reason == "" {
		reason = "stalled"
	}
	lesson := "A previous run " + reason + " while using " + tools + ". Vary the approach or ask the user after two failed attempts instead of retrying the same calls."
	if len(lesson) > maxGuardrailChars {
		lesson = lesson[:maxGuardrailChars] + "…"
	}
	return lesson
}

// RecordOutcomeSQL is the *sql.DB form used by the unattended loop.
func RecordOutcomeSQL(db *sql.DB, metric Storage.AgentRunMetric) {
	if db == nil {
		return
	}
	metric.FailingTools = Storage.ParseFailingTools(metric.FailingTools)
	if err := Storage.RecordAgentRunMetric(db, metric); err != nil {
		log.Printf("learning: run outcome not recorded: %v", err)
	}
	if !stalled(metric.Status) || metric.FailingTools == "" {
		return
	}
	lesson := buildLesson(metric.Status, metric.FailingTools)
	if err := Storage.UpsertRunGuardrailSQL(db, metric.AgentID, metric.FailingTools, lesson); err != nil {
		log.Printf("learning: guardrail not saved: %v", err)
	}
}

// GuardrailsPrompt renders the failure-derived lessons for an agent. It is
// kept separate from Memory.ToolLessonsPrompt so the two sources can be
// compared, capped and disabled independently.
func GuardrailsPrompt(db *Storage.DB, agentID string, limit int) string {
	if db == nil {
		return ""
	}
	rows, err := db.ListRunGuardrails(agentID, limit)
	if err != nil || len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Lessons from earlier runs\n")
	for _, g := range rows {
		b.WriteString("- ")
		b.WriteString(g.Lesson)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// Consolidate prunes guardrails that went stale without being reinforced, so
// a one-off fluke does not haunt every future conversation forever.
func Consolidate(db *Storage.DB) {
	if db == nil {
		return
	}
	if err := db.PruneRunGuardrails(time.Now().Add(-guardrailTTL).UnixMilli(), 2); err != nil {
		log.Printf("learning: guardrail prune failed: %v", err)
	}
}

// Start runs consolidation in the background. It is intentionally silent:
// learning must never add latency to a user turn.
func Start(ctx context.Context, db *Storage.DB) {
	Consolidate(db)
	go func() {
		ticker := time.NewTicker(consolidateInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				Consolidate(db)
			}
		}
	}()
}

// RecordRecovery remembers that a tool that had failed later succeeded when
// the approach changed. It is the positive half of the loop: guardrails say
// "don't do this", recoveries say "this worked instead".
func RecordRecovery(db *Storage.DB, agentID, tool, failure, recovery string) {
	if db == nil || agentID == "" || tool == "" || recovery == "" {
		return
	}
	if err := db.UpsertRecovery(agentID, tool, trimLesson(failure), trimLesson(recovery)); err != nil {
		log.Printf("learning: recovery not saved: %v", err)
	}
}

// RecoveriesPrompt renders the lessons that replaced a dead end with a working
// approach, so the model starts from what already worked.
func RecoveriesPrompt(db *Storage.DB, agentID string, limit int) string {
	if db == nil {
		return ""
	}
	rows, err := db.ListRecoveries(agentID, limit)
	if err != nil || len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## Approaches that worked after a failure\n")
	for _, r := range rows {
		b.WriteString("- When ")
		b.WriteString(r.Signature)
		b.WriteString(" failed, ")
		b.WriteString(r.Recovery)
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func trimLesson(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxGuardrailChars {
		return s[:maxGuardrailChars] + "…"
	}
	return s
}
