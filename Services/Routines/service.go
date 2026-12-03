// Package Routines learns the user's recurring work from local history and
// turns it into a proposal, never an action. It also proposes reminders from
// commitments the assistant made in recent turns. Everything is local; the
// small model is used only to name a routine, and a deterministic fallback
// covers its absence.
package Routines

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/anyscapelabs/argus/Services/Proactive"
	"github.com/anyscapelabs/argus/Services/Scheduler/spec"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	routinesKey        = "routines.enabled"
	remindersKey       = "smart_reminders.enabled"
	routineAgent       = "default"
	minOccurrences     = 3
	lookbackDays       = 28
	mineInterval       = 6 * time.Hour
	reminderLookback   = 36 * time.Hour
	maxProposalsPerRun = 5
)

// GoalCreator is wired to Responsibility.CreateProposed in main.go so this
// package owns no dependency on the engine's transaction details.
type GoalCreator func(ctx context.Context, agentID, title, goal string, criteria []string, schedule spec.Schedule) (string, error)

type Service struct {
	Core       *Shared.Core
	Proactive  *Proactive.Service
	CreateGoal GoalCreator

	cancel  context.CancelFunc
	done    chan struct{}
	running atomic.Bool
}

func New(core *Shared.Core, proactive *Proactive.Service) *Service {
	s := &Service{Core: core, Proactive: proactive}
	if proactive != nil {
		proactive.Register("routine", Proactive.Applier{Apply: s.applyGoal})
		proactive.Register("reminder", Proactive.Applier{Apply: s.applyGoal})
	}
	return s
}

func (s *Service) SetGoalCreator(fn GoalCreator) { s.CreateGoal = fn }

func (s *Service) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if err := s.Core.Bootstrap(ctx); err != nil {
		return err
	}
	s.Core.OnEvent(func(name string, data any) {
		if name != Shared.EventSettingsChanged {
			return
		}
		m, ok := data.(map[string]string)
		if !ok || m["value"] != "true" {
			return
		}
		if m["key"] == routinesKey || m["key"] == remindersKey {
			s.scheduleImmediateRun()
		}
	})
	s.Start(context.Background())
	return nil
}

// CheckNow runs one mining pass on demand, under a bounded context. It refuses
// to overlap a pass already in flight rather than queueing another one.
func (s *Service) CheckNow() Shared.ActionResult {
	if s == nil || s.Core == nil || s.Core.DB == nil {
		return Shared.ActionResult{Error: Shared.NewError(Shared.CodeNotConfigured, "The agent is still starting")}
	}
	if !s.running.CompareAndSwap(false, true) {
		return Shared.ActionResult{Error: Shared.NewError(Shared.CodeBusy, "Routines scan is already running")}
	}
	defer s.running.Store(false)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := s.runOnce(ctx); err != nil {
		return Shared.ActionResult{Error: Shared.NewError(Shared.CodeProviderError, err.Error())}
	}
	return Shared.ActionResult{Ok: true}
}

// scheduleImmediateRun debounces a settings change into a single pass so a
// burst of saves does not stack runs. It re-checks the flags after the delay
// and yields to any pass that started in the meantime.
func (s *Service) scheduleImmediateRun() {
	go func() {
		time.Sleep(500 * time.Millisecond)
		if !s.routinesEnabled() && !s.remindersEnabled() {
			return
		}
		if !s.running.CompareAndSwap(false, true) {
			return
		}
		defer s.running.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := s.runOnce(ctx); err != nil {
			log.Printf("routines: run failed: %v", err)
		}
	}()
}

func (s *Service) ServiceShutdown() error { s.Stop(); return nil }

func (s *Service) routinesEnabled() bool  { return s.flag(routinesKey) }
func (s *Service) remindersEnabled() bool { return s.flag(remindersKey) }

func (s *Service) flag(key string) bool {
	if s.Core == nil || s.Core.DB == nil {
		return false
	}
	v, found, err := s.Core.DB.GetAppSetting(key)
	return err == nil && found && v == "true"
}

func (s *Service) Start(ctx context.Context) {
	if s == nil || s.Core == nil || s.Core.DB == nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		// First pass shortly after startup, then on a slow loop so mining is
		// cheap and never competes with a turn.
		timer := time.NewTimer(2 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if s.running.CompareAndSwap(false, true) {
					s.RunOnce(ctx)
					s.running.Store(false)
				}
				timer.Reset(mineInterval)
			}
		}
	}()
}

func (s *Service) Stop() {
	if s.cancel != nil {
		s.cancel()
	}
}

// RunOnce performs one mining pass. It is exported so tests and a manual
// "check now" button can drive it.
func (s *Service) RunOnce(ctx context.Context) {
	_ = s.runOnce(ctx)
}

func (s *Service) runOnce(ctx context.Context) error {
	var firstErr error
	if s.routinesEnabled() {
		if err := s.mineRoutines(ctx); err != nil {
			log.Printf("routines: mining failed: %v", err)
			firstErr = err
		}
	}
	if s.remindersEnabled() {
		if err := s.mineReminders(ctx); err != nil {
			log.Printf("routines: reminder scan failed: %v", err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

type occurrence struct {
	agent string
	text  string
	when  time.Time
}

func (s *Service) mineRoutines(ctx context.Context) error {
	since := time.Now().AddDate(0, 0, -lookbackDays).UnixMilli()
	rows, err := s.Core.DB.SQL().Query(`SELECT agent_id, text, created_at FROM messages WHERE role='user' AND kind='' AND created_at>=? AND trim(text)<>'' ORDER BY created_at`, since)
	if err != nil {
		return err
	}
	defer rows.Close()
	type bucket struct {
		weekday, hour int
		dates         map[string]bool
		sample        string
		texts         []string
	}
	buckets := map[string]*bucket{}
	for rows.Next() {
		var o occurrence
		var created int64
		if err := rows.Scan(&o.agent, &o.text, &created); err != nil {
			return err
		}
		o.when = time.UnixMilli(created).Local()
		sig := intentSignature(o.text)
		if sig == "" {
			continue
		}
		key := fmt.Sprintf("%d:%d:%s", int(o.when.Weekday()), o.when.Hour(), sig)
		b := buckets[key]
		if b == nil {
			b = &bucket{weekday: int(o.when.Weekday()), hour: o.when.Hour(), dates: map[string]bool{}, sample: o.text}
			buckets[key] = b
		}
		b.dates[o.when.Format(time.DateOnly)] = true
		b.texts = append(b.texts, o.text)
	}
	existing, err := Storage.ListRoutines(s.Core.DB.SQL(), routineAgent, "")
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, r := range existing {
		known[r.Signature] = true
	}
	var candidates []Storage.LearnedRoutine
	for key, b := range buckets {
		if len(b.texts) < minOccurrences || len(b.dates) < 2 {
			continue
		}
		parts := strings.SplitN(key, ":", 3)
		sig := parts[2]
		if known[sig] {
			continue
		}
		confidence := 0.4 + float64(len(b.texts))*0.1
		if confidence > 0.9 {
			confidence = 0.9
		}
		title := s.nameRoutine(ctx, b.sample)
		evidence, _ := json.Marshal(map[string]any{"count": len(b.texts), "days": len(b.dates), "sample": truncate(b.sample, 160)})
		candidates = append(candidates, Storage.LearnedRoutine{
			AgentID: routineAgent, Signature: sig, Title: title,
			Intent: truncate(b.sample, 300), Weekday: b.weekday, Hour: b.hour, Minute: 0,
			Occurrences: len(b.texts), Confidence: confidence, EvidenceJSON: string(evidence),
			Status: Storage.ProactiveProposed,
		})
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].Occurrences > candidates[j].Occurrences })
	for i, r := range candidates {
		if i >= maxProposalsPerRun || ctx.Err() != nil {
			break
		}
		if err := Storage.UpsertRoutine(s.Core.DB.SQL(), r); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{
			"routine_id": r.ID, "weekday": r.Weekday, "hour": r.Hour, "minute": r.Minute,
			"title": r.Title, "intent": r.Intent,
		})
		_, err := s.Proactive.Propose(ctx, Storage.ProactiveAction{
			AgentID:      routineAgent,
			Kind:         "routine",
			Title:        "Start a weekly routine: " + r.Title,
			Detail:       fmt.Sprintf("You do this around %s %02d:00. I can run it automatically.", weekdayName(r.Weekday), r.Hour),
			PayloadJSON:  payload,
			EvidenceJSON: json.RawMessage(r.EvidenceJSON),
			Confidence:   r.Confidence,
		})
		if err != nil {
			return err
		}
	}
	return rows.Err()
}

var commitWords = []string{"i'll", "i will", "remind me", "follow up", "will send", "will do", "send you", "get back to you", "will check"}

func (s *Service) mineReminders(ctx context.Context) error {
	since := time.Now().Add(-reminderLookback).UnixMilli()
	rows, err := s.Core.DB.SQL().Query(`SELECT id, agent_id, text, created_at FROM messages WHERE role='assistant' AND status='complete' AND created_at>=? AND trim(text)<>'' ORDER BY created_at DESC LIMIT 50`, since)
	if err != nil {
		return err
	}
	defer rows.Close()
	type row struct {
		id, agent, text string
		created         int64
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.agent, &r.text, &r.created); err != nil {
			return err
		}
		all = append(all, r)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	now := time.Now()
	proposed := 0
	for _, r := range all {
		if proposed >= maxProposalsPerRun || ctx.Err() != nil {
			break
		}
		low := strings.ToLower(r.text)
		if !containsAny(low, commitWords) {
			continue
		}
		key := "reminder:" + r.id
		if seen, _ := s.seen("reminder", key); seen {
			continue
		}
		at, ok := dueFromText(low, now)
		if !ok {
			continue
		}
		summary := truncate(firstSentence(r.text), 160)
		payload, _ := json.Marshal(map[string]any{
			"at": at.UnixMilli(), "text": summary,
			"schedule": spec.Schedule{At: at.UnixMilli()},
		})
		_ = Storage.UpsertObservation(s.Core.DB.SQL(), r.agent, "reminder", key, summary, r.created)
		_, err := s.Proactive.Propose(ctx, Storage.ProactiveAction{
			AgentID:     r.agent,
			Kind:        "reminder",
			Title:       "Remind you: " + summary,
			Detail:      "You said you'd follow up. I can bring it back at " + at.Format("Mon 15:04") + ".",
			PayloadJSON: payload,
			Confidence:  0.55,
		})
		if err != nil {
			return err
		}
		proposed++
	}
	return nil
}

func (s *Service) seen(kind, key string) (bool, error) {
	var n int
	err := s.Core.DB.SQL().QueryRow(`SELECT count(*) FROM observations WHERE agent_id=? AND kind=? AND key=?`, routineAgent, kind, key).Scan(&n)
	return n > 0, err
}

// applyGoal creates the Responsibility behind an approved routine or reminder.
func (s *Service) applyGoal(ctx context.Context, p Storage.ProactiveAction) (map[string]any, error) {
	if s.CreateGoal == nil {
		return nil, errors.New("routines: goal creation is not wired")
	}
	var payload struct {
		RoutineID string        `json:"routine_id"`
		Weekday   int           `json:"weekday"`
		Hour      int           `json:"hour"`
		Minute    int           `json:"minute"`
		Title     string        `json:"title"`
		Intent    string        `json:"intent"`
		At        int64         `json:"at"`
		Text      string        `json:"text"`
		Schedule  spec.Schedule `json:"schedule"`
	}
	if err := json.Unmarshal(p.PayloadJSON, &payload); err != nil {
		return nil, err
	}
	var schedule spec.Schedule
	var title, goal string
	if p.Kind == "reminder" {
		if payload.At <= 0 {
			return nil, errors.New("routines: reminder has no time")
		}
		schedule = spec.Schedule{At: payload.At}
		title = "Follow up: " + truncate(payload.Text, 120)
		goal = "Bring this back to the user at the agreed time and help them complete it: " + payload.Text
	} else {
		title = payload.Title
		if title == "" {
			title = "Recurring routine"
		}
		goal = "Carry out the routine the user performs: " + payload.Intent
		if payload.Schedule.Freq != "" {
			schedule = payload.Schedule
		} else {
			schedule = spec.Schedule{Freq: spec.FreqWeekly, Weekdays: []int{payload.Weekday}, Time: fmt.Sprintf("%02d:%02d", payload.Hour, payload.Minute)}
		}
	}
	id, err := s.CreateGoal(ctx, p.AgentID, title, goal, []string{"The routine is completed and reported back."}, schedule)
	if err != nil {
		return nil, err
	}
	if payload.RoutineID != "" {
		_ = Storage.SetRoutineStatus(s.Core.DB.SQL(), payload.RoutineID, "active", id)
	}
	return map[string]any{"responsibility_id": id}, nil
}

func (s *Service) nameRoutine(ctx context.Context, sample string) string {
	fallback := "Recurring: " + truncate(sample, 60)
	if s.Proactive == nil || s.Proactive.Chat == nil {
		return fallback
	}
	out, err := s.Proactive.Decide(ctx, "You name recurring routines. Reply with a 2-6 word title, no punctuation, no quotes.", "User request: "+truncate(sample, 300), 40)
	if err != nil || strings.TrimSpace(out) == "" {
		return fallback
	}
	return truncate(strings.Trim(out, "\"'."), 60)
}

var wordRE = regexp.MustCompile(`[a-z0-9]+`)

// intentSignature is a coarse, deterministic key for "the same request".
func intentSignature(text string) string {
	words := wordRE.FindAllString(strings.ToLower(text), -1)
	stop := map[string]bool{"please": true, "can": true, "you": true, "could": true, "would": true, "the": true, "a": true, "an": true, "to": true, "for": true, "me": true, "my": true, "i": true, "and": true, "of": true, "on": true, "in": true, "at": true, "is": true, "it": true, "that": true, "this": true}
	var kept []string
	for _, w := range words {
		if stop[w] {
			continue
		}
		kept = append(kept, w)
		if len(kept) == 6 {
			break
		}
	}
	if len(kept) < 2 {
		return ""
	}
	return strings.Join(kept, "-")
}

func dueFromText(low string, now time.Time) (time.Time, bool) {
	base := now.Add(24 * time.Hour)
	// "tomorrow"
	if strings.Contains(low, "tomorrow") {
		return time.Date(base.Year(), base.Month(), base.Day(), 9, 0, 0, 0, now.Location()), true
	}
	if strings.Contains(low, "next week") {
		d := now.AddDate(0, 0, 7)
		return time.Date(d.Year(), d.Month(), d.Day(), 9, 0, 0, 0, now.Location()), true
	}
	if m := regexp.MustCompile(`in (\d+) (hour|hours|day|days)`).FindStringSubmatch(low); m != nil {
		var n int
		fmt.Sscanf(m[1], "%d", &n)
		if strings.Contains(m[2], "day") {
			return now.Add(time.Duration(n) * 24 * time.Hour), true
		}
		return now.Add(time.Duration(n) * time.Hour), true
	}
	// "on monday" / "next monday"
	for i, name := range []string{"sunday", "monday", "tuesday", "wednesday", "thursday", "friday", "saturday"} {
		if strings.Contains(low, name) {
			delta := (i - int(now.Weekday()) + 7) % 7
			if delta == 0 {
				delta = 7
			}
			d := now.AddDate(0, 0, delta)
			return time.Date(d.Year(), d.Month(), d.Day(), 9, 0, 0, 0, now.Location()), true
		}
	}
	return time.Time{}, false
}

func containsAny(low string, words []string) bool {
	for _, w := range words {
		if strings.Contains(low, w) {
			return true
		}
	}
	return false
}

func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, ".\n!"); i > 0 {
		return s[:i+1]
	}
	return s
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func weekdayName(d int) string {
	if d < 0 || d > 6 {
		return ""
	}
	return []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}[d]
}

var _ = sql.ErrNoRows
