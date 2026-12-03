package Storage

import (
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/google/uuid"
)

// Proactive action statuses. A proposal is inert until the user acts on it.
const (
	ProactiveProposed  = "proposed"
	ProactiveApplied   = "applied"
	ProactiveDismissed = "dismissed"
	ProactiveUndone    = "undone"
	ProactiveFailed    = "failed"
)

// ProactiveAction is one thing Argus noticed and wants to do, or did. It is the
// durable record behind every propose-first surface: the organizer's move, the
// inbox's archive/trash/label/draft, a learned routine and a smart reminder.
// Nothing here executes on its own; PayloadJSON says what to do and UndoJSON
// how to reverse it.
type ProactiveAction struct {
	ID           string          `json:"id"`
	AgentID      string          `json:"agent_id"`
	Kind         string          `json:"kind"`
	Title        string          `json:"title"`
	Detail       string          `json:"detail"`
	Status       string          `json:"status"`
	PayloadJSON  json.RawMessage `json:"payload"`
	UndoJSON     json.RawMessage `json:"undo"`
	EvidenceJSON json.RawMessage `json:"evidence"`
	Confidence   float64         `json:"confidence"`
	CreatedAt    int64           `json:"created_at"`
	UpdatedAt    int64           `json:"updated_at"`
	AppliedAt    *int64          `json:"applied_at"`
	Error        string          `json:"error"`
}

// LearnedRoutine is a recurring behaviour mined from history. It is a proposal
// until the user accepts it, at which point a Responsibility is created and
// its ID is recorded here.
type LearnedRoutine struct {
	ID               string  `json:"id"`
	AgentID          string  `json:"agent_id"`
	Signature        string  `json:"signature"`
	Title            string  `json:"title"`
	Intent           string  `json:"intent"`
	Weekday          int     `json:"weekday"`
	Hour             int     `json:"hour"`
	Minute           int     `json:"minute"`
	Occurrences      int     `json:"occurrences"`
	Confidence       float64 `json:"confidence"`
	EvidenceJSON     string  `json:"evidence"`
	Status           string  `json:"status"`
	ResponsibilityID string  `json:"responsibility_id"`
	CreatedAt        int64   `json:"created_at"`
	UpdatedAt        int64   `json:"updated_at"`
	LastSeenAt       int64   `json:"last_seen_at"`
}

// Observation is a local, summary-only record of something the routine miner
// uses. It never stores message bodies or file contents.
type Observation struct {
	ID        string `json:"id"`
	AgentID   string `json:"agent_id"`
	Kind      string `json:"kind"`
	Key       string `json:"key"`
	Summary   string `json:"summary"`
	Count     int    `json:"count"`
	FirstSeen int64  `json:"first_seen"`
	LastSeen  int64  `json:"last_seen"`
}

// LearnedRecovery is self-healing knowledge: a failed approach and the
// different approach that succeeded in its place.
type LearnedRecovery struct {
	ID        string `json:"id"`
	AgentID   string `json:"agent_id"`
	Signature string `json:"signature"`
	Failure   string `json:"failure"`
	Recovery  string `json:"recovery"`
	Hits      int    `json:"hits"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

func migration29(db *DB) error {
	return db.WithTx(func(tx *sql.Tx) error {
		stmts := []string{
			`CREATE TABLE IF NOT EXISTS proactive_actions (
				id TEXT PRIMARY KEY,
				agent_id TEXT NOT NULL,
				kind TEXT NOT NULL,
				title TEXT NOT NULL,
				detail TEXT NOT NULL DEFAULT '',
				status TEXT NOT NULL DEFAULT 'proposed',
				payload_json TEXT NOT NULL DEFAULT '{}',
				undo_json TEXT NOT NULL DEFAULT '{}',
				evidence_json TEXT NOT NULL DEFAULT '{}',
				confidence REAL NOT NULL DEFAULT 0,
				created_at INTEGER NOT NULL,
				updated_at INTEGER NOT NULL,
				applied_at INTEGER,
				error TEXT NOT NULL DEFAULT ''
			)`,
			`CREATE INDEX IF NOT EXISTS idx_proactive_status ON proactive_actions(agent_id, status, created_at DESC)`,
			`CREATE TABLE IF NOT EXISTS learned_routines (
				id TEXT PRIMARY KEY,
				agent_id TEXT NOT NULL,
				signature TEXT NOT NULL,
				title TEXT NOT NULL,
				intent TEXT NOT NULL,
				weekday INTEGER NOT NULL,
				hour INTEGER NOT NULL,
				minute INTEGER NOT NULL,
				occurrences INTEGER NOT NULL,
				confidence REAL NOT NULL,
				evidence_json TEXT NOT NULL DEFAULT '',
				status TEXT NOT NULL DEFAULT 'proposed',
				responsibility_id TEXT NOT NULL DEFAULT '',
				created_at INTEGER NOT NULL,
				updated_at INTEGER NOT NULL,
				last_seen_at INTEGER NOT NULL,
				UNIQUE(agent_id, signature)
			)`,
			`CREATE TABLE IF NOT EXISTS observations (
				id TEXT PRIMARY KEY,
				agent_id TEXT NOT NULL,
				kind TEXT NOT NULL,
				key TEXT NOT NULL,
				summary TEXT NOT NULL DEFAULT '',
				count INTEGER NOT NULL DEFAULT 1,
				first_seen INTEGER NOT NULL,
				last_seen INTEGER NOT NULL,
				UNIQUE(agent_id, kind, key)
			)`,
			`CREATE TABLE IF NOT EXISTS learned_recoveries (
				id TEXT PRIMARY KEY,
				agent_id TEXT NOT NULL,
				signature TEXT NOT NULL,
				failure TEXT NOT NULL,
				recovery TEXT NOT NULL,
				hits INTEGER NOT NULL DEFAULT 1,
				created_at INTEGER NOT NULL,
				updated_at INTEGER NOT NULL,
				UNIQUE(agent_id, signature)
			)`,
		}
		for _, stmt := range stmts {
			if _, err := tx.Exec(stmt); err != nil {
				return err
			}
		}
		return nil
	})
}

func InsertProactive(q RowsDB, p ProactiveAction) error {
	if p.ID == "" {
		p.ID = "pa_" + uuid.NewString()
	}
	now := nowUnixMs()
	if p.CreatedAt == 0 {
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	if p.Status == "" {
		p.Status = ProactiveProposed
	}
	_, err := q.Exec(`INSERT INTO proactive_actions
		(id,agent_id,kind,title,detail,status,payload_json,undo_json,evidence_json,confidence,created_at,updated_at,error)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.ID, p.AgentID, p.Kind, p.Title, p.Detail, p.Status,
		rawOrEmpty(p.PayloadJSON), rawOrEmpty(p.UndoJSON), rawOrEmpty(p.EvidenceJSON),
		p.Confidence, p.CreatedAt, p.UpdatedAt, p.Error)
	return err
}

func ReadProactive(q RowsDB, id string) (ProactiveAction, error) {
	var p ProactiveAction
	var payload, undo, evidence string
	err := q.QueryRow(`SELECT id,agent_id,kind,title,detail,status,payload_json,undo_json,evidence_json,confidence,created_at,updated_at,applied_at,error FROM proactive_actions WHERE id=?`, id).
		Scan(&p.ID, &p.AgentID, &p.Kind, &p.Title, &p.Detail, &p.Status, &payload, &undo, &evidence, &p.Confidence, &p.CreatedAt, &p.UpdatedAt, &p.AppliedAt, &p.Error)
	if err != nil {
		return p, err
	}
	p.PayloadJSON = json.RawMessage(payload)
	p.UndoJSON = json.RawMessage(undo)
	p.EvidenceJSON = json.RawMessage(evidence)
	return p, nil
}

func ListProactive(q RowsDB, agentID, status string, limit int) ([]ProactiveAction, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	query := `SELECT id,agent_id,kind,title,detail,status,payload_json,undo_json,evidence_json,confidence,created_at,updated_at,applied_at,error FROM proactive_actions WHERE agent_id=?`
	args := []any{agentID}
	if status != "" {
		query += ` AND status=?`
		args = append(args, status)
	}
	query += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProactiveAction
	for rows.Next() {
		var p ProactiveAction
		var payload, undo, evidence string
		if err := rows.Scan(&p.ID, &p.AgentID, &p.Kind, &p.Title, &p.Detail, &p.Status, &payload, &undo, &evidence, &p.Confidence, &p.CreatedAt, &p.UpdatedAt, &p.AppliedAt, &p.Error); err != nil {
			return nil, err
		}
		p.PayloadJSON = json.RawMessage(payload)
		p.UndoJSON = json.RawMessage(undo)
		p.EvidenceJSON = json.RawMessage(evidence)
		out = append(out, p)
	}
	return out, rows.Err()
}

func SetProactiveStatus(q RowsDB, id, status, errText string) error {
	now := nowUnixMs()
	var applied any
	if status == ProactiveApplied {
		applied = now
	}
	_, err := q.Exec(`UPDATE proactive_actions SET status=?,updated_at=?,applied_at=coalesce(?,applied_at),error=? WHERE id=?`,
		status, now, applied, errText, id)
	return err
}

func UpsertRoutine(q RowsDB, r LearnedRoutine) error {
	if r.ID == "" {
		r.ID = "rt_" + uuid.NewString()
	}
	now := nowUnixMs()
	if r.CreatedAt == 0 {
		r.CreatedAt = now
	}
	if r.LastSeenAt == 0 {
		r.LastSeenAt = now
	}
	r.UpdatedAt = now
	if r.Status == "" {
		r.Status = ProactiveProposed
	}
	_, err := q.Exec(`INSERT INTO learned_routines
		(id,agent_id,signature,title,intent,weekday,hour,minute,occurrences,confidence,evidence_json,status,responsibility_id,created_at,updated_at,last_seen_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(agent_id, signature) DO UPDATE SET
		title=excluded.title, intent=excluded.intent, weekday=excluded.weekday, hour=excluded.hour,
		minute=excluded.minute, occurrences=excluded.occurrences, confidence=excluded.confidence,
		evidence_json=excluded.evidence_json, updated_at=excluded.updated_at, last_seen_at=excluded.last_seen_at`,
		r.ID, r.AgentID, r.Signature, r.Title, r.Intent, r.Weekday, r.Hour, r.Minute,
		r.Occurrences, r.Confidence, r.EvidenceJSON, r.Status, r.ResponsibilityID,
		r.CreatedAt, r.UpdatedAt, r.LastSeenAt)
	return err
}

func ListRoutines(q RowsDB, agentID, status string) ([]LearnedRoutine, error) {
	query := `SELECT id,agent_id,signature,title,intent,weekday,hour,minute,occurrences,confidence,evidence_json,status,responsibility_id,created_at,updated_at,last_seen_at FROM learned_routines WHERE agent_id=?`
	args := []any{agentID}
	if status != "" {
		query += ` AND status=?`
		args = append(args, status)
	}
	query += ` ORDER BY confidence DESC, last_seen_at DESC`
	rows, err := q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LearnedRoutine
	for rows.Next() {
		var r LearnedRoutine
		if err := rows.Scan(&r.ID, &r.AgentID, &r.Signature, &r.Title, &r.Intent, &r.Weekday, &r.Hour, &r.Minute, &r.Occurrences, &r.Confidence, &r.EvidenceJSON, &r.Status, &r.ResponsibilityID, &r.CreatedAt, &r.UpdatedAt, &r.LastSeenAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func SetRoutineStatus(q RowsDB, id, status, responsibilityID string) error {
	_, err := q.Exec(`UPDATE learned_routines SET status=?, responsibility_id=?, updated_at=? WHERE id=?`,
		status, responsibilityID, nowUnixMs(), id)
	return err
}

func UpsertObservation(q RowsDB, agentID, kind, key, summary string, at int64) error {
	if at == 0 {
		at = nowUnixMs()
	}
	_, err := q.Exec(`INSERT INTO observations (id,agent_id,kind,key,summary,count,first_seen,last_seen)
		VALUES (?,?,?,?,?,1,?,?)
		ON CONFLICT(agent_id,kind,key) DO UPDATE SET summary=excluded.summary, count=observations.count+1, last_seen=excluded.last_seen`,
		"ob_"+uuid.NewString(), agentID, kind, key, summary, at, at)
	return err
}

// ObservationCounts returns (weekday, hour) buckets of an observation kind,
// used by the routine miner. It aggregates locally and never leaves the device.
func ObservationCounts(q RowsDB, agentID, kind string) (map[int]map[int]int, error) {
	rows, err := q.Query(`SELECT key, count FROM observations WHERE agent_id=? AND kind=?`, agentID, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]map[int]int{}
	for rows.Next() {
		var key string
		var n int
		if err := rows.Scan(&key, &n); err != nil {
			return nil, err
		}
		parts := strings.Split(key, ":")
		if len(parts) != 2 {
			continue
		}
		wd, err := strconv.Atoi(parts[0])
		if err != nil {
			continue
		}
		hr, err := strconv.Atoi(parts[1])
		if err != nil {
			continue
		}
		if out[wd] == nil {
			out[wd] = map[int]int{}
		}
		out[wd][hr] += n
	}
	return out, rows.Err()
}

func UpsertRecovery(q RowsDB, agentID, signature, failure, recovery string) error {
	now := nowUnixMs()
	_, err := q.Exec(`INSERT INTO learned_recoveries (id,agent_id,signature,failure,recovery,hits,created_at,updated_at)
		VALUES (?,?,?,?,?,1,?,?)
		ON CONFLICT(agent_id,signature) DO UPDATE SET recovery=excluded.recovery, hits=learned_recoveries.hits+1, updated_at=excluded.updated_at`,
		"rc_"+uuid.NewString(), agentID, signature, failure, recovery, now, now)
	return err
}

func ListRecoveries(q RowsDB, agentID string, limit int) ([]LearnedRecovery, error) {
	if limit <= 0 {
		limit = 6
	}
	rows, err := q.Query(`SELECT id,agent_id,signature,failure,recovery,hits,created_at,updated_at FROM learned_recoveries WHERE agent_id=? ORDER BY hits DESC, updated_at DESC LIMIT ?`, agentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LearnedRecovery
	for rows.Next() {
		var r LearnedRecovery
		if err := rows.Scan(&r.ID, &r.AgentID, &r.Signature, &r.Failure, &r.Recovery, &r.Hits, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func rawOrEmpty(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "{}"
	}
	return string(raw)
}

func (db *DB) UpsertRecovery(agentID, signature, failure, recovery string) error {
	return UpsertRecovery(db.conn, agentID, signature, failure, recovery)
}

func (db *DB) ListRecoveries(agentID string, limit int) ([]LearnedRecovery, error) {
	return ListRecoveries(db.conn, agentID, limit)
}
