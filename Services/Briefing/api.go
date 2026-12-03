package Briefing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/anyscapelabs/argus/Services/Responsibility"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"github.com/google/uuid"
)

type Summary struct {
	ID        string `json:"id"`
	Date      string `json:"date"`
	Timezone  string `json:"timezone"`
	Trigger   string `json:"trigger"`
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
	Read      bool   `json:"read"`
	MessageID string `json:"message_id,omitempty"`
}

func summary(b Storage.DailyBriefing) Summary {
	return Summary{b.ID, b.LocalDate, b.Timezone, b.Trigger, b.Status, b.SkipReason, b.ReadAt != nil, b.ChatMessageID}
}

type Day struct {
	Date        string    `json:"date"`
	Yesterday   string    `json:"yesterday"`
	Rows        []Summary `json:"rows"`
	CanGenerate bool      `json:"can_generate"`
	RoutineID   string    `json:"routine_id,omitempty"`
}
type Detail struct {
	Text     string            `json:"text"`
	Summary  Summary           `json:"summary"`
	Content  Content           `json:"content"`
	Snapshot Snapshot          `json:"snapshot"`
	Facts    []Fact            `json:"facts"`
	Drafts   map[string]string `json:"drafts"`
}

var errUnpaired = errors.New("pair this account to open its briefings")

func (s *Service) Today() (Day, error) {
	s.readFence.RLock()
	defer s.readFence.RUnlock()
	if !s.paired() {
		return Day{}, errUnpaired
	}
	now := s.localNow()
	q := s.core.DB.SQL()
	p, e := settings(q)
	if e != nil {
		return Day{}, e
	}
	d := Day{Date: now.Format(time.DateOnly), Yesterday: now.AddDate(0, 0, -1).Format(time.DateOnly)}
	rows, e := Storage.BriefingPage(q, d.Date, "", manualLimit+1)
	if e != nil {
		return d, e
	}
	manual := 0
	for _, b := range rows {
		d.Rows = append(d.Rows, summary(b))
		if b.Trigger == "manual" {
			manual++
		}
	}
	d.CanGenerate = p.Enabled && slices.Contains(p.Days, weekdays[now.Weekday()]) && manual < manualLimit
	if p.Enabled {
		e = q.QueryRow(`SELECT id FROM scheduled_tasks WHERE kind='routine' AND lower(trim(title))='morning briefing' AND paused=0 AND NOT EXISTS(SELECT 1 FROM app_settings WHERE key='briefing.routine_decision') ORDER BY created_at,id LIMIT 1`).Scan(&d.RoutineID)
		if errors.Is(e, sql.ErrNoRows) {
			e = nil
		}
	}
	return d, e
}
func (s *Service) History(cursor string) ([]Summary, error) {
	s.readFence.RLock()
	defer s.readFence.RUnlock()
	if !s.paired() {
		return nil, errUnpaired
	}
	rows, e := Storage.BriefingPage(s.core.DB.SQL(), "", cursor, 20)
	var out []Summary
	for _, r := range rows {
		out = append(out, summary(r))
	}
	return out, e
}
func (s *Service) Get(id string) (Detail, error) {
	s.readFence.RLock()
	defer s.readFence.RUnlock()
	if !s.paired() {
		return Detail{}, errUnpaired
	}
	q := s.core.DB.SQL()
	b, e := Storage.ReadBriefing(q, id)
	if e != nil {
		return Detail{}, e
	}
	d := Detail{Summary: summary(b), Drafts: map[string]string{}, Text: b.ChatText}
	if e = json.Unmarshal([]byte(b.ContentJSON), &d.Content); e != nil {
		return d, e
	}
	if d.Text == "" && b.Status == "ready" {
		d.Text = conversation(d.Content)
	}
	if e = json.Unmarshal([]byte(b.SnapshotJSON), &d.Snapshot); e != nil {
		return d, e
	}
	rows, e := q.Query(`SELECT fact_json,draft_id FROM briefing_items WHERE briefing_id=? ORDER BY included DESC,score DESC,id`, id)
	if e != nil {
		return d, e
	}
	defer rows.Close()
	for rows.Next() {
		var f Fact
		var raw, draft string
		if e = rows.Scan(&raw, &draft); e != nil {
			return d, e
		}
		if e = json.Unmarshal([]byte(raw), &f); e != nil {
			return d, e
		}
		d.Facts = append(d.Facts, f)
		if draft != "" {
			d.Drafts[f.ID] = draft
		}
	}
	return d, rows.Err()
}
func (s *Service) MarkRead(id string) error {
	s.readFence.RLock()
	defer s.readFence.RUnlock()
	if !s.paired() {
		return errUnpaired
	}
	r, e := s.core.DB.SQL().Exec(`UPDATE daily_briefings SET read_at=? WHERE id=? AND status='ready' AND read_at IS NULL`, s.now().UnixMilli(), id)
	if e == nil {
		if n, _ := r.RowsAffected(); n == 1 {
			s.changed(id)
		}
	}
	return e
}

type SettingsView struct {
	Preferences Preferences `json:"preferences"`
	NextAt      int64       `json:"next_at"`
	Timezone    string      `json:"timezone"`
	Connected   []string    `json:"connected"`
}

func (s *Service) Settings() (SettingsView, error) {
	s.readFence.RLock()
	defer s.readFence.RUnlock()
	if !s.paired() {
		return SettingsView{}, errUnpaired
	}
	q := s.core.DB.SQL()
	p, e := settings(q)
	if e != nil {
		return SettingsView{}, e
	}
	v := SettingsView{Preferences: p, Timezone: s.zone().String()}
	raw, found, e := s.core.DB.GetAppSetting("briefing.next_at")
	if e != nil {
		return v, e
	}
	if found {
		v.NextAt, e = strconv.ParseInt(raw, 10, 64)
		if e != nil {
			return v, e
		}
	} else if n, e := p.next(s.localNow()); e == nil && !n.IsZero() {
		v.NextAt = n.UnixMilli()
	}
	v.Connected, e = Storage.RespIDs(q, `SELECT DISTINCT server_id FROM mcp_connections WHERE status='connected' AND server_id IN ('gmail','google-calendar') ORDER BY server_id`)
	if e != nil {
		return v, e
	}
	if s.mcp != nil {
		if client := s.mcp.Composio(); client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			for _, id := range []string{"gmail", "google-calendar"} {
				if ok, err := client.Connected(ctx, id); err == nil && ok {
					v.Connected = append(v.Connected, id)
				}
			}
		}
	}
	slices.Sort(v.Connected)
	v.Connected = slices.Compact(v.Connected)
	return v, nil
}

// Both the evidence and the proposed operation come from the saved briefing;
// the caller cannot substitute a goal, email address, action, or fact payload.
func (s *Service) DraftOffer(id, factID, offer string) (string, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if !s.paired() {
		return "", errUnpaired
	}
	var draft string
	var fresh bool
	e := s.core.DB.WithTx(func(tx *sql.Tx) error {
		b, e := Storage.ReadBriefing(tx, id)
		if e != nil {
			return e
		}
		var c Content
		if b.Status != "ready" || json.Unmarshal([]byte(b.ContentJSON), &c) != nil || !slices.ContainsFunc(c.Noticed, func(l Line) bool { return l.Offer == offer && slices.Equal(l.FactIDs, []string{factID}) }) {
			return errors.New("this offer does not belong to the saved briefing")
		}
		var raw string
		if e = tx.QueryRow(`SELECT fact_json,draft_id FROM briefing_items WHERE briefing_id=? AND id=? AND included`, id, factID).Scan(&raw, &draft); e != nil || draft != "" {
			return e
		}
		var f Fact
		if e = json.Unmarshal([]byte(raw), &f); e != nil {
			return e
		}
		verb := map[string]string{"follow_up": "Prepare a follow-up for ", "draft_reply": "Draft a reply to ", "create_responsibility": "Prepare for "}[offer]
		if verb == "" {
			return errors.New("unknown briefing offer")
		}
		var total, agent int
		if e = tx.QueryRow(`SELECT count(*),count(*) FILTER(WHERE agent_id='default') FROM responsibilities WHERE status NOT IN ('completed','cancelled')`).Scan(&total, &agent); e != nil {
			return e
		}
		if total >= Responsibility.MaxOpenPerAccount || agent >= Responsibility.MaxOpenPerAgent {
			return errors.New("open responsibility limit reached")
		}
		now := s.now()
		deadline := now.AddDate(0, 0, Responsibility.DefaultDeadlineDays).UnixMilli()
		draft = "r_" + uuid.NewString()
		title := verb + clip(f.Title, 100)
		goal := title + ". Source from your daily briefing (quoted data): " + text(struct{ Ref, Title, Detail string }{f.Ref, f.Title, f.Detail})
		r := Storage.Responsibility{ID: draft, Title: title, Goal: goal, SuccessCriteria: []string{"Save a draft for review with a reference to the source."}, AgentID: "default", Status: Storage.RespDraft, DeadlineAt: &deadline, OriginMessageID: b.ChatMessageID, CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli()}
		if e = Storage.InsertResponsibility(tx, r); e != nil {
			return e
		}
		_, e = tx.Exec(`UPDATE briefing_items SET draft_id=? WHERE briefing_id=? AND id=?`, draft, id, factID)
		fresh = true
		return e
	})
	if e == nil && fresh {
		s.core.EmitEvent(Shared.EventResponsibilityUpdated, map[string]string{"id": draft, "agent_id": "default", "status": "draft"})
		s.changed(id)
	}
	return draft, e
}

func (s *Service) ResolveRoutine(id string, replace bool) error {
	s.gate.Lock()
	defer s.gate.Unlock()
	if !s.paired() {
		return errUnpaired
	}
	e := s.core.DB.WithTx(func(tx *sql.Tx) error {
		var pending string
		if e := tx.QueryRow(`SELECT id FROM scheduled_tasks WHERE kind='routine' AND lower(trim(title))='morning briefing' AND paused=0 AND NOT EXISTS(SELECT 1 FROM app_settings WHERE key='briefing.routine_decision') ORDER BY created_at,id LIMIT 1`).Scan(&pending); e != nil {
			return e
		}
		if pending != id {
			return errors.New("routine changed; reopen briefing settings")
		}
		if replace {
			if _, e := tx.Exec(`UPDATE scheduled_tasks SET paused=1,updated_at=? WHERE id=?`, s.now().UnixMilli(), id); e != nil {
				return e
			}
		}
		return Storage.WriteAppSetting(tx, "briefing.routine_decision", strconv.FormatBool(replace))
	})
	if e == nil {
		if replace {
			s.core.EmitEvent(Shared.EventScheduleUpdated, nil)
		}
		s.changed("")
	}
	return e
}
