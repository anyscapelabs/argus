package session

import (
	"database/sql"
	"errors"
	"time"
)

type BGRun struct {
	SessionID string
	PID       int
	Status    string
	Error     string
	Updated   string
}

type BGInboxItem struct {
	ID        string
	SessionID string
	Prompt    string
	Status    string
	Created   string
	Updated   string
	Result    string
	Error     string
}

func SetBGRun(sessionID string, pid int, status, errMsg string) error {
	d, err := openDB()
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = d.Exec(`INSERT INTO bg_runs(session_id,pid,status,error,updated) VALUES(?,?,?,?,?)
		ON CONFLICT(session_id) DO UPDATE SET pid=excluded.pid, status=excluded.status, error=excluded.error, updated=excluded.updated`,
		sessionID, pid, status, errMsg, now)
	return err
}

func GetBGRun(sessionID string) (BGRun, error) {
	d, err := openDB()
	if err != nil {
		return BGRun{}, err
	}
	var r BGRun
	err = d.QueryRow(`SELECT session_id,pid,status,error,updated FROM bg_runs WHERE session_id=?`, sessionID).Scan(&r.SessionID, &r.PID, &r.Status, &r.Error, &r.Updated)
	if errors.Is(err, sql.ErrNoRows) {
		return BGRun{SessionID: sessionID, Status: "unknown"}, nil
	}
	return r, err
}

func EnqueueBGPrompt(sessionID, prompt string) (BGInboxItem, error) {
	d, err := openDB()
	if err != nil {
		return BGInboxItem{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	item := BGInboxItem{ID: newID(), SessionID: sessionID, Prompt: prompt, Status: "pending", Created: now, Updated: now}
	_, err = d.Exec(`INSERT INTO bg_inbox(id,session_id,prompt,status,created,updated,result,error) VALUES(?,?,?,?,?,?,?,?)`,
		item.ID, item.SessionID, item.Prompt, item.Status, item.Created, item.Updated, "", "")
	return item, err
}

func ClaimNextBGPrompt(sessionID string) (BGInboxItem, bool, error) {
	d, err := openDB()
	if err != nil {
		return BGInboxItem{}, false, err
	}
	tx, err := d.Begin()
	if err != nil {
		return BGInboxItem{}, false, err
	}
	defer tx.Rollback()
	var item BGInboxItem
	err = tx.QueryRow(`SELECT id,session_id,prompt,status,created,updated,result,error FROM bg_inbox WHERE session_id=? AND status='pending' ORDER BY created LIMIT 1`, sessionID).
		Scan(&item.ID, &item.SessionID, &item.Prompt, &item.Status, &item.Created, &item.Updated, &item.Result, &item.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return BGInboxItem{}, false, nil
	}
	if err != nil {
		return BGInboxItem{}, false, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if _, err := tx.Exec(`UPDATE bg_inbox SET status='running', updated=? WHERE id=? AND status='pending'`, now, item.ID); err != nil {
		return BGInboxItem{}, false, err
	}
	if err := tx.Commit(); err != nil {
		return BGInboxItem{}, false, err
	}
	item.Status = "running"
	item.Updated = now
	return item, true, nil
}

func FinishBGPrompt(id, status, result, errMsg string) error {
	d, err := openDB()
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = d.Exec(`UPDATE bg_inbox SET status=?, updated=?, result=?, error=? WHERE id=?`, status, now, result, errMsg, id)
	return err
}

func ListBGInbox(sessionID string, limit int) ([]BGInboxItem, error) {
	d, err := openDB()
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.Query(`SELECT id,session_id,prompt,status,created,updated,result,error FROM bg_inbox WHERE session_id=? ORDER BY created DESC LIMIT ?`, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BGInboxItem
	for rows.Next() {
		var item BGInboxItem
		if err := rows.Scan(&item.ID, &item.SessionID, &item.Prompt, &item.Status, &item.Created, &item.Updated, &item.Result, &item.Error); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

func HasPendingBGPrompt(sessionID string) (bool, error) {
	d, err := openDB()
	if err != nil {
		return false, err
	}
	var n int
	err = d.QueryRow(`SELECT count(*) FROM bg_inbox WHERE session_id=? AND status='pending'`, sessionID).Scan(&n)
	return n > 0, err
}
