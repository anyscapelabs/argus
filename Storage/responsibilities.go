package Storage

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

const (
	RespDraft           = "draft"
	RespActive          = "active"
	RespWaiting         = "waiting"
	RespWaitingApproval = "waiting_approval"
	RespBlocked         = "blocked"
	RespPaused          = "paused"
	RespCompleted       = "completed"
	RespCancelled       = "cancelled"
	TriggerSchedule     = "schedule"
	TriggerEvent        = "event"
	ApprovalPending     = "pending"
	ApprovalApproved    = "approved"
	ApprovalDenied      = "denied"
	ApprovalRevoked     = "revoked"
	ApprovalExpired     = "expired"
)

func ResponsibilityTerminal(s string) bool { return s == RespCancelled || s == RespCompleted }
func ResponsibilityStatusValid(s string) bool {
	switch s {
	case RespDraft, RespActive, RespWaiting, RespWaitingApproval, RespBlocked, RespPaused, RespCompleted, RespCancelled:
		return true
	}
	return false
}
func NormalizeGoal(s string) string { return strings.Join(strings.Fields(strings.ToLower(s)), " ") }

type Progress struct {
	Done   int    `json:"done"`
	Target int    `json:"target"`
	Unit   string `json:"unit"`
}
type Budget struct {
	MaxRunsPerDay     int     `json:"max_runs_per_day,omitempty"`
	MaxSpendPerDayUSD float64 `json:"max_spend_per_day_usd,omitempty"`
	MaxSpendPerRunUSD float64 `json:"max_spend_per_run_usd,omitempty"`
}
type Responsibility struct {
	ID                  string   `json:"id"`
	AgentID             string   `json:"agent_id"`
	Title               string   `json:"title"`
	Goal                string   `json:"goal"`
	SuccessCriteria     []string `json:"success_criteria"`
	Status              string   `json:"status"`
	StatusReason        string   `json:"status_reason"`
	Progress            Progress `json:"progress"`
	NextAction          string   `json:"next_action"`
	NextRunAt           *int64   `json:"next_run_at"`
	DeadlineAt          *int64   `json:"deadline_at"`
	Budget              Budget   `json:"budget"`
	ToolScope           []string `json:"tool_scope"`
	RunsToday           int      `json:"runs_today"`
	RunsDay             string   `json:"runs_day"`
	ConsecutiveFailures int      `json:"consecutive_failures"`
	SpendTodayUSD       float64  `json:"spend_today_usd"`
	OriginMessageID     string   `json:"origin_message_id"`
	CreatedAt           int64    `json:"created_at"`
	UpdatedAt           int64    `json:"updated_at"`
	CompletedAt         *int64   `json:"completed_at"`
	Version             int      `json:"version"`
	PausedFrom          string   `json:"paused_from,omitempty"`
}
type Trigger struct {
	ID               string `json:"id"`
	ResponsibilityID string `json:"responsibility_id"`
	Type             string `json:"type"`
	At               *int64 `json:"at"`
	ScheduleJSON     string `json:"schedule_json"`
	Event            string `json:"event"`
	FilterJSON       string `json:"filter_json"`
	Active           bool   `json:"active"`
	LastFiredAt      *int64 `json:"last_fired_at"`
}
type Run struct {
	ID               string  `json:"id"`
	ResponsibilityID string  `json:"responsibility_id"`
	TriggerID        string  `json:"trigger_id"`
	StartedAt        int64   `json:"started_at"`
	EndedAt          *int64  `json:"ended_at"`
	StopReason       string  `json:"stop_reason"`
	ResultJSON       string  `json:"result_json"`
	ToolCalls        int     `json:"tool_calls"`
	Rounds           int     `json:"rounds"`
	InputTokens      int     `json:"input_tokens"`
	OutputTokens     int     `json:"output_tokens"`
	CostUSD          float64 `json:"cost_usd"`
	Error            string  `json:"error"`
}
type Approval struct {
	ID               string `json:"id"`
	ResponsibilityID string `json:"responsibility_id"`
	RunID            string `json:"run_id"`
	ActionKind       string `json:"action_kind"`
	PayloadJSON      string `json:"payload_json"`
	PayloadHash      string `json:"payload_hash"`
	Summary          string `json:"summary"`
	Status           string `json:"status"`
	ActionID         string `json:"action_id"`
	ExpiresAt        int64  `json:"expires_at"`
	ResolvedAt       *int64 `json:"resolved_at"`
}

// Both *sql.Tx and *sql.DB implement this. Related writes (claim + run,
// transition + approval + notice, settlement + accounting) share one commit.
type RowsDB interface {
	Exec(string, ...any) (sql.Result, error)
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

func (db *DB) WithTx(f func(*sql.Tx) error) error {
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

var ErrStale = errors.New("responsibility changed; refresh and try again")

const respCols = `id,agent_id,title,goal,success_criteria_json,status,status_reason,progress_json,next_action,next_run_at,deadline_at,budget_json,tool_scope_json,runs_today,runs_day,consecutive_failures,spend_today_usd,origin_message_id,created_at,updated_at,completed_at,version,paused_from`

func scanResp(row rowScanner) (Responsibility, error) {
	var r Responsibility
	var criteria, progress, budget, scope []byte
	err := row.Scan(&r.ID, &r.AgentID, &r.Title, &r.Goal, &criteria, &r.Status, &r.StatusReason, &progress, &r.NextAction, &r.NextRunAt, &r.DeadlineAt, &budget, &scope, &r.RunsToday, &r.RunsDay, &r.ConsecutiveFailures, &r.SpendTodayUSD, &r.OriginMessageID, &r.CreatedAt, &r.UpdatedAt, &r.CompletedAt, &r.Version, &r.PausedFrom)
	if err == nil {
		err = errors.Join(json.Unmarshal(criteria, &r.SuccessCriteria), json.Unmarshal(progress, &r.Progress), json.Unmarshal(budget, &r.Budget), json.Unmarshal(scope, &r.ToolScope))
	}
	return r, err
}
func ReadResponsibility(q RowsDB, id string) (Responsibility, error) {
	return scanResp(q.QueryRow(`SELECT `+respCols+` FROM responsibilities WHERE id=?`, id))
}
func RespList(q RowsDB, agent, filter string) ([]Responsibility, error) {
	rows, err := q.Query(`SELECT `+respCols+` FROM responsibilities WHERE agent_id=? AND (? IN ('','all') OR (?='open' AND status NOT IN ('completed','cancelled')) OR status=?) ORDER BY status IN ('completed','cancelled'),updated_at DESC,id`, agent, filter, filter, filter)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Responsibility
	for rows.Next() {
		r, err := scanResp(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func encoded(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
func InsertResponsibility(q RowsDB, r Responsibility) error {
	if !ResponsibilityStatusValid(r.Status) {
		return errors.New("invalid responsibility status")
	}
	_, err := q.Exec(`INSERT INTO responsibilities (`+respCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, r.ID, r.AgentID, r.Title, r.Goal, encoded(r.SuccessCriteria), r.Status, r.StatusReason, encoded(r.Progress), r.NextAction, r.NextRunAt, r.DeadlineAt, encoded(r.Budget), encoded(r.ToolScope), r.RunsToday, r.RunsDay, r.ConsecutiveFailures, r.SpendTodayUSD, r.OriginMessageID, r.CreatedAt, r.UpdatedAt, r.CompletedAt, r.Version, r.PausedFrom)
	return err
}

// SaveResponsibility is the state machine's compare-and-swap, including all
// associated fields so no intermediate version can be observed.
func SaveResponsibility(q RowsDB, r *Responsibility, from string) error {
	if !ResponsibilityStatusValid(r.Status) {
		return errors.New("invalid responsibility status")
	}
	res, err := q.Exec(`UPDATE responsibilities SET title=?,goal=?,success_criteria_json=?,status=?,status_reason=?,progress_json=?,next_action=?,next_run_at=?,paused_from=?,runs_today=?,runs_day=?,consecutive_failures=?,spend_today_usd=?,updated_at=?,completed_at=?,version=version+1 WHERE id=? AND status=? AND version=?`, r.Title, r.Goal, encoded(r.SuccessCriteria), r.Status, r.StatusReason, encoded(r.Progress), r.NextAction, r.NextRunAt, r.PausedFrom, r.RunsToday, r.RunsDay, r.ConsecutiveFailures, r.SpendTodayUSD, r.UpdatedAt, r.CompletedAt, r.ID, from, r.Version)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrStale
	}
	r.Version++
	return nil
}
func AddTrigger(q RowsDB, t Trigger) error {
	_, err := q.Exec(`INSERT INTO responsibility_triggers(id,responsibility_id,type,at,schedule_json,event,filter_json,active) VALUES(?,?,?,?,?,?,?,?)`, t.ID, t.ResponsibilityID, t.Type, t.At, t.ScheduleJSON, t.Event, t.FilterJSON, t.Active)
	return err
}
func RespTriggers(q RowsDB, id string) ([]Trigger, error) {
	rows, err := q.Query(`SELECT id,responsibility_id,type,at,schedule_json,event,filter_json,active,last_fired_at FROM responsibility_triggers WHERE responsibility_id=? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Trigger
	for rows.Next() {
		var t Trigger
		if err = rows.Scan(&t.ID, &t.ResponsibilityID, &t.Type, &t.At, &t.ScheduleJSON, &t.Event, &t.FilterJSON, &t.Active, &t.LastFiredAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
func RespRuns(q RowsDB, id, cursor string, limit int) ([]Run, error) {
	rows, err := q.Query(`SELECT id,responsibility_id,trigger_id,started_at,ended_at,stop_reason,result_json,tool_calls,rounds,input_tokens,output_tokens,cost_usd,error FROM responsibility_runs WHERE responsibility_id=? AND (?='' OR (started_at,id)<(SELECT started_at,id FROM responsibility_runs WHERE responsibility_id=? AND id=?)) ORDER BY started_at DESC,id DESC LIMIT ?`, id, cursor, id, cursor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var r Run
		if err = rows.Scan(&r.ID, &r.ResponsibilityID, &r.TriggerID, &r.StartedAt, &r.EndedAt, &r.StopReason, &r.ResultJSON, &r.ToolCalls, &r.Rounds, &r.InputTokens, &r.OutputTokens, &r.CostUSD, &r.Error); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
func ReadApproval(q RowsDB, id string) (Approval, error) {
	var a Approval
	err := q.QueryRow(`SELECT id,responsibility_id,run_id,action_kind,payload_json,payload_hash,summary,status,COALESCE(action_id,''),expires_at,resolved_at FROM responsibility_approvals WHERE id=?`, id).Scan(&a.ID, &a.ResponsibilityID, &a.RunID, &a.ActionKind, &a.PayloadJSON, &a.PayloadHash, &a.Summary, &a.Status, &a.ActionID, &a.ExpiresAt, &a.ResolvedAt)
	return a, err
}
func RespEvent(q RowsDB, id, run, kind, key, payload string, now int64) (bool, error) {
	res, err := q.Exec(`INSERT INTO responsibility_events(id,responsibility_id,run_id,type,payload_json,dedupe_key,created_at) VALUES(lower(hex(randomblob(16))),?,?,?,?,?,?) ON CONFLICT(dedupe_key) DO NOTHING`, id, run, kind, payload, key, now)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
func RespIDs(q RowsDB, query string, args ...any) ([]string, error) {
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
func PruneResponsibilityHistory(q RowsDB, before int64, keep int) error {
	for _, t := range []struct{ table, col string }{{"responsibility_runs", "started_at"}, {"responsibility_events", "created_at"}} {
		_, err := q.Exec(`DELETE FROM `+t.table+` WHERE `+t.col+` < ? AND id IN (SELECT id FROM (SELECT id,row_number() OVER (PARTITION BY responsibility_id ORDER BY `+t.col+` DESC,id DESC) n FROM `+t.table+`) WHERE n>?)`, before, keep)
		if err != nil {
			return err
		}
	}
	return nil
}
