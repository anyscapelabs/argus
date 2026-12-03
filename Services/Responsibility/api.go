package Responsibility

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/anyscapelabs/argus/Services/Scheduler/spec"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
)

type ArtifactLink struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}
type Detail struct {
	Responsibility Storage.Responsibility `json:"responsibility"`
	Triggers       []Storage.Trigger      `json:"triggers"`
	Runs           []Storage.Run          `json:"runs"`
	Artifacts      []ArtifactLink         `json:"artifacts"`
	Approval       *Storage.Approval      `json:"approval"`
}

func (s *Service) List(agentID, filter string) ([]Storage.Responsibility, error) {
	done, err := s.enter()
	if err != nil {
		return nil, err
	}
	defer done()
	return Storage.RespList(s.db().SQL(), agentID, filter)
}
func (s *Service) Runs(id, cursor string) ([]Storage.Run, error) {
	done, err := s.enter()
	if err != nil {
		return nil, err
	}
	defer done()
	return Storage.RespRuns(s.db().SQL(), id, cursor, 20)
}
func (s *Service) Get(id string) (Detail, error) {
	done, err := s.enter()
	if err != nil {
		return Detail{}, err
	}
	defer done()
	q := s.db().SQL()
	var d Detail
	if d.Responsibility, err = Storage.ReadResponsibility(q, id); err != nil {
		return d, err
	}
	if d.Triggers, err = Storage.RespTriggers(q, id); err != nil {
		return d, err
	}
	if d.Runs, err = Storage.RespRuns(q, id, "", 20); err != nil {
		return d, err
	}
	arts, err := s.db().ListArtifactsForResponsibility(id, 1000)
	if err != nil {
		return d, err
	}
	for _, a := range arts {
		d.Artifacts = append(d.Artifacts, ArtifactLink{a.ID, a.Title})
	}
	var aid string
	err = q.QueryRow(`SELECT id FROM responsibility_approvals WHERE responsibility_id=? AND status='pending'`, id).Scan(&aid)
	if errors.Is(err, sql.ErrNoRows) {
		return d, nil
	}
	if err != nil {
		return d, err
	}
	a, err := Storage.ReadApproval(q, aid)
	d.Approval = &a
	return d, err
}
func (s *Service) Accept(id string) error { return s.control(id, "accept", "") }
func (s *Service) Pause(id string) error  { return s.control(id, "pause", "") }
func (s *Service) Resume(id string) error { return s.control(id, "resume", "") }
func (s *Service) Cancel(id, reason string) error {
	return s.control(id, "cancel", strings.TrimSpace(reason))
}
func (s *Service) cancel(id, reason string) error {
	err := s.change(id, func(c *change) error { return c.move(Storage.RespCancelled, reason) })
	if err == nil {
		s.cancelFlights(id)
	}
	return err
}
func (s *Service) control(id, op, reason string) error {
	done, err := s.enter()
	if err != nil {
		return err
	}
	defer done()
	if op == "cancel" {
		if reason == "" {
			reason = "by you"
		}
		if len(reason) > 200 {
			return errors.New("stop reason too long")
		}
		return s.cancel(id, reason)
	}
	err = s.change(id, func(c *change) error {
		switch op {
		case "accept":
			if c.from != Storage.RespDraft {
				return errors.New("not a draft")
			}
			if err := c.move(Storage.RespActive, ""); err != nil {
				return err
			}
			return initialDue(c.tx, &c.r, c.now)
		case "pause":
			return c.move(Storage.RespPaused, "")
		case "resume":
			if c.from != Storage.RespPaused && c.from != Storage.RespBlocked {
				return errors.New("not paused or blocked")
			}
			target := Storage.RespActive
			due, pausedFrom := c.r.NextRunAt, c.r.PausedFrom
			if c.r.PausedFrom == Storage.RespWaiting {
				target = Storage.RespWaiting
			}
			c.r.ConsecutiveFailures = 0
			if err := c.move(target, ""); err != nil {
				return err
			}
			if pausedFrom == Storage.RespActive || pausedFrom == Storage.RespWaiting {
				c.r.NextRunAt = due
			}
			return nil
		}
		return errors.New("unknown operation")
	})
	if err == nil && op == "pause" {
		s.cancelFlights(id)
	}
	return err
}

type triggerInput struct {
	Type     string            `json:"type"`
	At       int64             `json:"at"`
	Schedule *spec.Schedule    `json:"schedule"`
	Event    string            `json:"event"`
	Filter   map[string]string `json:"filter"`
}
type intent struct {
	ID           string         `json:"id"`
	Title        string         `json:"title"`
	Goal         string         `json:"goal"`
	Criteria     []string       `json:"success_criteria"`
	Triggers     []triggerInput `json:"triggers"`
	Scope        []string       `json:"tool_scope"`
	Deadline     int64          `json:"deadline_at"`
	Target       int            `json:"target"`
	Unit         string         `json:"unit"`
	RequestQuote string         `json:"request_quote"`
}

func validText(s string, min, max int) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(s))
	return n >= min && n <= max
}
func trigger(t triggerInput, rid string, now int64) (Storage.Trigger, error) {
	out := Storage.Trigger{ID: id("tr_"), ResponsibilityID: rid, Type: t.Type, Active: true, FilterJSON: jsonText(t.Filter)}
	switch t.Type {
	case Storage.TriggerEvent:
		if err := validateFilter(t.Event, t.Filter); err != nil {
			return out, err
		}
		out.Event = t.Event
	case Storage.TriggerSchedule:
		sp := spec.Schedule{At: t.At}
		if t.Schedule != nil {
			sp = *t.Schedule
		}
		if err := sp.Validate(); err != nil {
			return out, err
		}
		if sp.Freq == "" && sp.At <= now {
			return out, errors.New("schedule time must be in the future")
		}
		if sp.EveryMinutes > 60*24*MaxDeadlineDays {
			return out, errors.New("interval exceeds deadline")
		}
		at, err := sp.NextAfter(now, now, time.Local)
		if err != nil {
			return out, err
		}
		out.At = &at
		out.ScheduleJSON = jsonText(sp)
	default:
		return out, errors.New("unknown trigger type")
	}
	return out, nil
}
func initialDue(q Storage.RowsDB, r *Storage.Responsibility, now int64) error {
	ts, err := Storage.RespTriggers(q, r.ID)
	if err != nil {
		return err
	}
	r.NextRunAt = nil
	for _, t := range ts {
		if t.Active && t.At != nil && (r.NextRunAt == nil || *t.At < *r.NextRunAt) {
			r.NextRunAt = t.At
		}
	}
	if len(ts) == 0 {
		r.NextRunAt = &now
	}
	return nil
}

// Called only through the typed chat dispatcher. The origin and actual user
// words come from the run envelope, never from model-supplied identifiers.
func InteractiveTool(s *Service, ctx context.Context, agent, origin, userText, name, args string) (string, error) {
	done, err := s.enter()
	if err != nil {
		return "", err
	}
	defer done()
	q := s.db().SQL()
	if name == "list_responsibilities" {
		rows, e := Storage.RespList(q, agent, "open")
		return jsonText(rows), e
	}
	if Shared.IsUnattended(ctx) || origin == "" || userText == "" || ctx.Err() != nil {
		return "", errors.New("requires a current interactive chat turn")
	}
	var in intent
	if len(args) > 24000 || json.Unmarshal([]byte(args), &in) != nil {
		return "", errors.New("invalid goal arguments")
	}
	var r Storage.Responsibility
	err = s.db().WithTx(func(tx *sql.Tx) error {
		now := s.now().UnixMilli()
		// If the conversation or tenant was removed while the model was
		// thinking, its previous turn no longer has creation authority.
		var current bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM messages WHERE id=? AND agent_id=? AND role='assistant' AND kind='' AND status='streaming')`, origin, agent).Scan(&current); err != nil {
			return err
		}
		if !current {
			return errors.New("originating chat turn has ended")
		}
		isNew := name == "create_responsibility"
		if !isNew && name != "update_responsibility" {
			return errors.New("unknown goal tool")
		}
		from := ""
		if isNew {
			r = Storage.Responsibility{ID: id("resp_"), AgentID: agent, OriginMessageID: origin, CreatedAt: now, Status: Storage.RespDraft}
			if explicitlyRequested(userText, in.RequestQuote) && strings.Contains(Storage.NormalizeGoal(userText), Storage.NormalizeGoal(in.Goal)) {
				r.Status = Storage.RespActive
			}
			r.Progress = Storage.Progress{Target: in.Target, Unit: in.Unit}
			r.ToolScope = in.Scope
			deadline := in.Deadline
			if deadline == 0 {
				deadline = now + DefaultDeadlineDays*86400000
			}
			if deadline <= now || deadline > now+MaxDeadlineDays*86400000 {
				return fmt.Errorf("deadline_at must be a future Unix-ms value within %d days of now (%d); got %d — call get_time_and_location and use its 'Unix ms now' as the anchor, or omit deadline_at", MaxDeadlineDays, now, deadline)
			}
			r.DeadlineAt = &deadline
		} else {
			var e error
			r, e = Storage.ReadResponsibility(tx, in.ID)
			if e != nil {
				return e
			}
			if r.AgentID != agent || Storage.ResponsibilityTerminal(r.Status) || r.Status == Storage.RespWaitingApproval {
				return errors.New("goal cannot be edited")
			}
			from = r.Status
		}
		if in.Title != "" {
			r.Title = strings.TrimSpace(in.Title)
		}
		if in.Goal != "" {
			r.Goal = strings.TrimSpace(in.Goal)
		}
		if in.Criteria != nil {
			r.SuccessCriteria = in.Criteria
		}
		if !validText(r.Title, MinTitleLength, 160) || !validText(r.Goal, MinGoalLength, 2000) || len(r.SuccessCriteria) == 0 || len(r.SuccessCriteria) > 16 || r.Progress.Target < 0 || len(r.Progress.Unit) > 60 {
			return errors.New("supply a concrete title, goal and success criteria")
		}
		for _, v := range r.SuccessCriteria {
			if !validText(v, 10, 500) {
				return errors.New("describe a measurable success criterion (10–500 characters)")
			}
		}
		if len(in.Triggers) > 12 || len(r.ToolScope) > 32 {
			return errors.New("too many triggers or tools")
		}
		for _, tool := range r.ToolScope {
			if !validText(tool, 1, 64) || !strings.Contains(tool, "__") {
				return errors.New("tool_scope takes exact projected MCP names")
			}
		}
		rows, e := Storage.RespList(tx, agent, "open")
		if e != nil {
			return e
		}
		for _, other := range rows {
			if other.ID != r.ID && Storage.NormalizeGoal(other.Goal) == Storage.NormalizeGoal(r.Goal) {
				if !isNew {
					return errors.New("goal already exists")
				}
				r = other
				return nil
			}
		}
		r.UpdatedAt = now
		if isNew {
			var n int
			if err := tx.QueryRow(`SELECT count(*) FROM responsibilities WHERE status NOT IN ('completed','cancelled')`).Scan(&n); err != nil {
				return err
			}
			if n >= MaxOpenPerAccount || len(rows) >= MaxOpenPerAgent {
				return errors.New("open responsibility limit reached")
			}
			if e = Storage.InsertResponsibility(tx, r); e != nil {
				return e
			}
			from = r.Status
		}
		if in.Triggers != nil {
			if _, e = tx.Exec(`DELETE FROM responsibility_triggers WHERE responsibility_id=?`, r.ID); e != nil {
				return e
			}
			for _, input := range in.Triggers {
				t, e := trigger(input, r.ID, now)
				if e != nil {
					return e
				}
				if e = Storage.AddTrigger(tx, t); e != nil {
					return e
				}
			}
		}
		if (isNew || in.Triggers != nil) && (r.Status == Storage.RespActive || r.Status == Storage.RespWaiting) {
			if e = initialDue(tx, &r, now); e != nil {
				return e
			}
		}
		return Storage.SaveResponsibility(tx, &r, from)
	})
	if err != nil {
		return "", err
	}
	s.publish(r, nil)
	return fmt.Sprintf("Responsibility %s (%s): %s", r.ID, r.Status, r.Title), nil
}

// A suggestion or a question is a draft. For an automatic start require a
// verbatim request (not a model-supplied boolean) from this user's message.
func explicitlyRequested(text, quote string) bool {
	s := Storage.NormalizeGoal(text)
	q := Storage.NormalizeGoal(quote)
	if s != q || len(q) < 10 {
		return false
	}
	s = strings.TrimPrefix(s, "please ")
	for _, lead := range []string{"can you ", "could you ", "i want you to ", "i need you to "} {
		s = strings.TrimPrefix(s, lead)
	}
	s = strings.TrimPrefix(s, "please ")
	for _, prefix := range []string{"find ", "follow up ", "get ", "track ", "draft ", "research ", "collect ", "monitor ", "create a responsibility ", "take responsibility ", "make sure ", "keep track "} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}
