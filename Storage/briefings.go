package Storage

import (
	"database/sql"
	"errors"
)

func migration26(db *DB) error {
	return db.WithTx(func(tx *sql.Tx) error {
		_, err := tx.Exec(`CREATE TABLE IF NOT EXISTS daily_briefings (
		 id TEXT PRIMARY KEY, local_date TEXT NOT NULL, timezone TEXT NOT NULL,
		 trigger TEXT NOT NULL CHECK(trigger IN ('scheduled','catch_up','manual')),
		 status TEXT NOT NULL CHECK(status IN ('pending','collecting','writing','ready','skipped','failed')),
		 skip_reason TEXT NOT NULL DEFAULT '', content_json TEXT NOT NULL DEFAULT '{}', snapshot_json TEXT NOT NULL DEFAULT '{}',
		 item_count INTEGER NOT NULL DEFAULT 0, model_ref TEXT NOT NULL DEFAULT '', cost_usd REAL NOT NULL DEFAULT 0,
		 created_at INTEGER NOT NULL, due_at INTEGER NOT NULL, generated_at INTEGER, notified_at INTEGER, read_at INTEGER, notification_claimed INTEGER NOT NULL DEFAULT 0);
		 CREATE UNIQUE INDEX IF NOT EXISTS briefing_once ON daily_briefings(local_date) WHERE trigger <> 'manual';
		 CREATE INDEX IF NOT EXISTS briefing_history ON daily_briefings(created_at DESC,id DESC);
		 CREATE TABLE IF NOT EXISTS briefing_items (
		 briefing_id TEXT NOT NULL REFERENCES daily_briefings(id) ON DELETE CASCADE, id TEXT NOT NULL,
		 source TEXT NOT NULL, source_ref TEXT NOT NULL, fact_json TEXT NOT NULL, score REAL NOT NULL,
		 reasons_json TEXT NOT NULL, included INTEGER NOT NULL, draft_id TEXT NOT NULL DEFAULT '', PRIMARY KEY(briefing_id,id));`)
		return err
	})
}

// A v26 install can already have saved and notified Home briefings. Track
// chat publication separately; clearing chat must not cause redelivery.
func migration27(db *DB) error {
	return db.WithTx(func(tx *sql.Tx) error {
		for _, col := range []string{"notification_claimed", "chat_message_id", "chat_text"} {
			var exists bool
			if e := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('daily_briefings') WHERE name=?)`, col).Scan(&exists); e != nil {
				return e
			}
			if !exists {
				definition := " TEXT NOT NULL DEFAULT ''"
				if col == "notification_claimed" {
					definition = " INTEGER NOT NULL DEFAULT 0"
				}
				if _, e := tx.Exec(`ALTER TABLE daily_briefings ADD COLUMN ` + col + definition); e != nil {
					return e
				}
			}
		}
		return nil
	})
}

type DailyBriefing struct {
	ID            string  `json:"id"`
	LocalDate     string  `json:"local_date"`
	Timezone      string  `json:"timezone"`
	Trigger       string  `json:"trigger"`
	Status        string  `json:"status"`
	SkipReason    string  `json:"skip_reason"`
	ContentJSON   string  `json:"content_json"`
	SnapshotJSON  string  `json:"snapshot_json"`
	ItemCount     int     `json:"item_count"`
	ModelRef      string  `json:"model_ref"`
	CostUSD       float64 `json:"cost_usd"`
	CreatedAt     int64   `json:"created_at"`
	DueAt         int64   `json:"due_at"`
	GeneratedAt   *int64  `json:"generated_at"`
	NotifiedAt    *int64  `json:"notified_at"`
	ReadAt        *int64  `json:"read_at"`
	ChatMessageID string  `json:"chat_message_id"`
	ChatText      string  `json:"chat_text"`
}

const briefingCols = `id,local_date,timezone,trigger,status,skip_reason,content_json,snapshot_json,item_count,model_ref,cost_usd,created_at,due_at,generated_at,notified_at,read_at,chat_message_id,chat_text`

func scanBriefing(r rowScanner) (b DailyBriefing, err error) {
	err = r.Scan(&b.ID, &b.LocalDate, &b.Timezone, &b.Trigger, &b.Status, &b.SkipReason, &b.ContentJSON, &b.SnapshotJSON, &b.ItemCount, &b.ModelRef, &b.CostUSD, &b.CreatedAt, &b.DueAt, &b.GeneratedAt, &b.NotifiedAt, &b.ReadAt, &b.ChatMessageID, &b.ChatText)
	return
}
func ReadBriefing(q RowsDB, id string) (DailyBriefing, error) {
	return scanBriefing(q.QueryRow(`SELECT `+briefingCols+` FROM daily_briefings WHERE id=?`, id))
}

// Before any network I/O: both admission limits are enforced in SQLite.
func ClaimBriefing(q RowsDB, b DailyBriefing, manualCap int) (bool, error) {
	r, err := q.Exec(`INSERT INTO daily_briefings(id,local_date,timezone,trigger,status,created_at,due_at) SELECT ?,?,?,?,'pending',?,? WHERE ?<>'manual' OR (SELECT count(*) FROM daily_briefings WHERE trigger='manual' AND local_date=?)<? ON CONFLICT DO NOTHING`, b.ID, b.LocalDate, b.Timezone, b.Trigger, b.CreatedAt, b.DueAt, b.Trigger, b.LocalDate, manualCap)
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n == 1, err
}

func BriefingPage(q RowsDB, day, cursor string, limit int) ([]DailyBriefing, error) {
	rows, err := q.Query(`SELECT `+briefingCols+` FROM daily_briefings WHERE (?='' OR local_date=?) AND (?='' OR (created_at,id)<(SELECT created_at,id FROM daily_briefings WHERE id=?)) ORDER BY created_at DESC,id DESC LIMIT ?`, day, day, cursor, cursor, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DailyBriefing{}
	for rows.Next() {
		b, e := scanBriefing(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// Reserve against all scheduled and manual rows before dispatch. An interrupted
// request keeps its reservation, even if the provider never returned usage.
func ReserveBriefingCost(db *DB, id string, cap, limit float64) (float64, error) {
	var reserved float64
	err := db.WithTx(func(tx *sql.Tx) error {
		var spent float64
		if err := tx.QueryRow(`SELECT coalesce(sum(cost_usd),0) FROM daily_briefings WHERE local_date=(SELECT local_date FROM daily_briefings WHERE id=?)`, id).Scan(&spent); err != nil {
			return err
		}
		reserved = min(limit, cap-spent)
		if reserved < 1e-8 {
			return errors.New("briefing daily budget spent")
		}
		_, err := tx.Exec(`UPDATE daily_briefings SET cost_usd=cost_usd+? WHERE id=?`, reserved, id)
		return err
	})
	return reserved, err
}
