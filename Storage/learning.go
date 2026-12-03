package Storage

import (
	"database/sql"
	"sort"
	"strings"

	"github.com/google/uuid"
)

// RunGuardrail is one deterministic lesson earned by a run that stalled. It
// is deliberately derived from the run's own metrics — no model call, no
// network, no new cost — and is injected into the next run's prompt so the
// same dead end is not walked twice.
type RunGuardrail struct {
	ID        string `json:"id"`
	AgentID   string `json:"agent_id"`
	Pattern   string `json:"pattern"`
	Lesson    string `json:"lesson"`
	Hits      int    `json:"hits"`
	CreatedAt int64  `json:"created_at"`
}

// migration28 adds the self-learning tables. agent_run_metrics already stored
// every run's stop reason but had no reader; failing_tools now travels with
// the metric so a stalled run can teach the next one.
func migration28(db *DB) error {
	return db.WithTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS learned_run_guardrails (
			id TEXT PRIMARY KEY,
			agent_id TEXT NOT NULL,
			pattern TEXT NOT NULL,
			lesson TEXT NOT NULL,
			hits INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			UNIQUE(agent_id, pattern)
		)`); err != nil {
			return err
		}
		if _, err := tx.Exec(`CREATE INDEX IF NOT EXISTS idx_run_guardrails_agent
			ON learned_run_guardrails(agent_id, updated_at DESC)`); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('agent_run_metrics') WHERE name='failing_tools')`).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			if _, err := tx.Exec(`ALTER TABLE agent_run_metrics ADD COLUMN failing_tools TEXT NOT NULL DEFAULT ''`); err != nil {
				return err
			}
		}
		return nil
	})
}

// UpsertRunGuardrail records (or strengthens) one failure-derived lesson.
func (db *DB) UpsertRunGuardrail(agentID, pattern, lesson string) error {
	return UpsertRunGuardrailSQL(db.conn, agentID, pattern, lesson)
}

// UpsertRunGuardrailSQL is the raw-handle form used by the unattended loop,
// which owns a *sql.DB rather than the Storage.DB wrapper.
func UpsertRunGuardrailSQL(db *sql.DB, agentID, pattern, lesson string) error {
	now := nowUnixMs()
	_, err := db.Exec(
		`INSERT INTO learned_run_guardrails (id, agent_id, pattern, lesson, hits, created_at, updated_at)
		 VALUES (?, ?, ?, ?, 1, ?, ?)
		 ON CONFLICT(agent_id, pattern) DO UPDATE SET
		 lesson = excluded.lesson, hits = learned_run_guardrails.hits + 1,
		 updated_at = excluded.updated_at`,
		"rg_"+uuid.NewString(), agentID, pattern, lesson, now, now,
	)
	return err
}

// ListRunGuardrails returns the strongest recent guardrails for an agent.
func (db *DB) ListRunGuardrails(agentID string, limit int) ([]RunGuardrail, error) {
	if limit <= 0 {
		limit = 8
	}
	rows, err := db.conn.Query(
		`SELECT id, agent_id, pattern, lesson, hits, created_at FROM learned_run_guardrails
		 WHERE agent_id = ? ORDER BY hits DESC, updated_at DESC LIMIT ?`, agentID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunGuardrail
	for rows.Next() {
		var g RunGuardrail
		if err := rows.Scan(&g.ID, &g.AgentID, &g.Pattern, &g.Lesson, &g.Hits, &g.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// PruneRunGuardrails drops stale, never-reinforced lessons so the prompt stays
// small and a one-off fluke cannot haunt an agent forever.
func (db *DB) PruneRunGuardrails(before int64, minHits int) error {
	_, err := db.conn.Exec(`DELETE FROM learned_run_guardrails WHERE updated_at < ? AND hits < ?`, before, minHits)
	return err
}

// RunOutcomeStats summarises an agent's loop history for settings/observability.
func (db *DB) RunOutcomeStats(agentID string) (map[string]int, error) {
	rows, err := db.conn.Query(
		`SELECT status, count(*) FROM agent_run_metrics WHERE agent_id = ? GROUP BY status`, agentID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			return nil, err
		}
		out[status] = n
	}
	return out, rows.Err()
}

// ParseFailingTools turns the stored comma-separated tool list into a stable
// signature. Order and duplicates are normalised so the same pattern always
// lands on the same guardrail row.
func ParseFailingTools(raw string) string {
	parts := strings.Split(raw, ",")
	seen := map[string]bool{}
	var kept []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		kept = append(kept, p)
	}
	sort.Strings(kept)
	if len(kept) > 4 {
		kept = kept[:4]
	}
	return strings.Join(kept, ",")
}
