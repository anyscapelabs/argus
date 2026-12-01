package Responsibility

import (
	"errors"
	"github.com/anyscapelabs/argus/Storage"
	"strings"
)

type waitFor struct {
	Event  string            `json:"event"`
	Filter map[string]string `json:"filter"`
}
type report struct {
	Status        string            `json:"status"`
	Summary       string            `json:"summary"`
	Progress      *Storage.Progress `json:"progress,omitempty"`
	Evidence      []string          `json:"evidence,omitempty"`
	NextAction    string            `json:"next_action,omitempty"`
	Minutes       int               `json:"next_run_in_minutes,omitempty"`
	Wait          *waitFor          `json:"wait_for,omitempty"`
	BlockedReason string            `json:"blocked_reason,omitempty"`
}

func validateReport(q Storage.RowsDB, r Storage.Responsibility, p report) error {
	if !validText(p.Summary, 1, 600) || len(p.NextAction) > 500 || len(p.Evidence) > 150 || len(p.BlockedReason) > 200 {
		return errors.New("invalid report summary or size")
	}
	switch p.Status {
	case "progress", "waiting", "blocked", "completed":
	default:
		return errors.New("unsupported report status (request_approval must supply the action)")
	}
	if p.Wait != nil {
		if err := validateFilter(p.Wait.Event, p.Wait.Filter); err != nil {
			return err
		}
	}
	seen := map[string]bool{}
	for _, ref := range p.Evidence {
		if seen[ref] {
			return errors.New("duplicate evidence")
		}
		seen[ref] = true
		kind, id, _ := strings.Cut(ref, ":")
		var query string
		switch kind {
		case "artifact":
			query = `SELECT EXISTS(SELECT 1 FROM artifacts WHERE responsibility_id=? AND id=?)`
		case "action":
			query = `SELECT EXISTS(SELECT 1 FROM responsibility_approvals a JOIN action_receipts b ON a.action_id=b.action_id WHERE a.status='approved' AND a.responsibility_id=? AND a.action_id=?)`
		default:
			return errors.New("unknown evidence kind")
		}
		var ok bool
		if err := q.QueryRow(query, r.ID, id).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return errors.New("evidence not owned or unconfirmed")
		}
	}
	g := p.Progress
	if g != nil && (g.Done < 0 || g.Target < 0 || len(g.Unit) > 60 || g.Done > len(seen) || (r.Progress.Target > 0 && g.Target != r.Progress.Target)) {
		return errors.New("progress is inconsistent with goal or evidence")
	}
	if p.Status == "completed" && (g == nil || g.Target <= 0 || g.Done < g.Target) {
		return errors.New("completion target not reached")
	}
	return nil
}
