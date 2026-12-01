// Package Scheduler runs the background engine that fires routines and
// reminders. The database's next_run_at column is the source of truth; the
// timer is only a convenience sleep, so a closed app or a lost network never
// loses a schedule — missed work re-surfaces on the next sweep.
//
// Routines coalesce: one missed fire is caught up if it is still inside its
// own period window, otherwise the moment is simply gone and the schedule
// advances. Reminders always catch up — a birthday greeting three hours late
// beats no greeting.
package Scheduler

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	servicechat "github.com/anyscapelabs/argus/Services/Chat"
	"github.com/anyscapelabs/argus/Services/Scheduler/spec"
	"github.com/anyscapelabs/argus/Services/Scheduler/wake"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"github.com/google/uuid"
)

// chatRunner is the slice of the Chat service the engine needs. Narrow on
// purpose: the scheduler depends on a behaviour, not on 700 lines of send.go.
type chatRunner interface {
	SendScheduledWake(agentID, text string, prepared func(Shared.SendResult)) Shared.SendResult
	OnRunFinished(fn func(servicechat.RunOutcome))
}

type pendingRun struct {
	taskID  string
	runID   string
	title   string
	agentID string
}

type Service struct {
	Core *Shared.Core
	Chat chatRunner

	mu           sync.Mutex
	pending      map[string]pendingRun // chat run id -> the schedule that fired it
	failures     wake.FailureTracker
	lastBusyAt   time.Time // when an agent-busy retry was last seen
	wake         *wake.Poke
	ctx          context.Context
	cancel       context.CancelFunc
	connectivity *wake.Online
}

const (
	maxSleep     = wake.MaxSleep     // the DB is truth; a long timer is never trusted
	offlineRetry = wake.OfflineRetry // re-probe interval while there is no network
)

func (s *Service) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	if err := s.Core.Bootstrap(ctx); err != nil {
		return err
	}
	if err := s.Core.DB.SweepAbandonedRuns(); err != nil {
		log.Printf("scheduler: abandoned-run sweep failed: %v", err)
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	// The engine hears about finished runs through the chat service itself,
	// so it never has to poll for the assistant row to settle.
	s.Chat.OnRunFinished(s.runFinished)
	// Task writes (the agent's tools, a pause) and a freed agent both demand
	// an immediate sweep, not the next timer tick: a routine that came due
	// while its agent was mid-chat must fire the moment that chat ends.
	s.wake = wake.NewPoke()
	s.connectivity = wake.NewOnline()
	s.Core.OnEvent(func(name string, _ any) {
		if name == Shared.EventScheduleUpdated {
			s.poke()
		}
	})
	go s.loop()
	return nil
}

// ServiceShutdown stops the engine's loop. Note the signature: Wails'
// ServiceShutdown interface takes no context, and a variant that does is
// silently never called.
func (s *Service) ServiceShutdown() error {
	if s.cancel != nil {
		s.cancel()
	}
	return nil
}

func (s *Service) loop() {
	for s.ctx.Err() == nil {
		// The first sweep runs at boot: everything that came due while the app
		// was closed fires as soon as the machine is back and online.
		wait, err := s.sweep(s.ctx)
		if err != nil {
			log.Printf("scheduler: sweep failed: %v", err)
			// A broken sweep must not spin the loop against a dead database.
			wait = maxSleep
		}
		s.wake.Sleep(s.ctx, wait)
	}
}

// poke nudges the loop into an immediate sweep. It never blocks and never
// queues more than one nudge: a sweep is cheap even when nothing is due.
func (s *Service) poke() {
	if s.wake != nil {
		s.wake.Poke()
	}
}

// scheduleDelay is how long the engine may sleep before the next work: zero
// when something is due and ready to fire, otherwise the distance to the next
// fire or to the earliest backoff release — capped by maxSleep either way.
func (s *Service) scheduleDelay() (time.Duration, error) {
	now := time.Now()
	nowMs := now.UnixMilli()
	due, err := s.Core.DB.DueScheduledTasks(nowMs)
	if err != nil {
		return 0, err
	}
	if len(due) > 0 {
		if ready := s.readyWait(due, now); ready > 0 {
			return ready, nil
		}
		s.mu.Lock()
		busyWait := time.Since(s.lastBusyAt) < 15*time.Second
		s.mu.Unlock()
		if busyWait {
			return 15 * time.Second, nil
		}
		return 0, nil
	}
	next, err := s.Core.DB.NextDueMs(nowMs)
	if err != nil {
		return 0, err
	}
	if next == 0 {
		return maxSleep, nil
	}
	d := time.Duration(next-nowMs) * time.Millisecond
	if d < 0 {
		d = 0
	}
	return d, nil
}

// readyWait is the shortest remaining backoff across the due tasks, zero as
// soon as any one of them is free to attempt.
func (s *Service) readyWait(due []Storage.ScheduledTask, now time.Time) time.Duration {
	var ids []string
	for _, t := range due {
		ids = append(ids, t.ID)
	}
	return s.failures.Remaining(ids, now)
}

// suppressed reports whether a task is sitting out a failure backoff.
func (s *Service) suppressed(id string, now time.Time) bool {
	return s.failures.Suppressed(id, now)
}

// noteFailure widens a task's backoff and returns how long it now waits.
func (s *Service) noteFailure(id string, now time.Time) time.Duration {
	return s.failures.NoteFailure(id, now)
}

func (s *Service) clearFailure(id string) {
	s.failures.ClearFailure(id)
}

// sweep attempts every due task and reports how long the caller should wait
// before the next one.
func (s *Service) sweep(ctx context.Context) (time.Duration, error) {
	// No network means no model calls; leave every task due and retry on the
	// probe interval instead of burning schedules against an offline agent.
	if !s.connectivity.Check() {
		return offlineRetry, nil
	}
	now := time.Now()
	due, err := s.Core.DB.DueScheduledTasks(now.UnixMilli())
	if err != nil {
		return 0, err
	}
	for _, t := range due {
		if ctx.Err() != nil {
			return 0, nil
		}
		if s.suppressed(t.ID, now) {
			continue
		}
		if err := s.fire(t, now.UnixMilli()); err != nil {
			log.Printf("scheduler: task %s (%s): %v", t.ID, t.Title, err)
		}
	}
	return s.scheduleDelay()
}

// fire executes one due task exactly once. A routine's next fire is written
// to the database before the agent is asked to work, so a crash or a failed
// run can never make it run twice; only a busy agent lets it retry, since
// nothing was started in that case.
func (s *Service) fire(t Storage.ScheduledTask, now int64) error {
	// Whatever this attempt does to the row — advance it, retire it, or stamp
	// a failure on it — the panel is told once, on the way out.
	defer s.notifyChanged()
	sp, err := spec.Decode(t.ScheduleJSON)
	if err != nil {
		_ = s.Core.DB.MarkTaskFired(t.ID, now, "spec unreadable: "+err.Error(), t.Kind == Storage.KindReminder)
		return fmt.Errorf("unreadable schedule: %w", err)
	}

	agentID := t.AgentID
	if agentID == "" {
		agentID = "default"
	}

	late := now - t.NextRunAt
	occurrenceAt := t.NextRunAt
	kindLabel := "routine"
	if t.Kind == Storage.KindReminder {
		kindLabel = "reminder"
	}
	// The wake text is what the model turns into behaviour, so it says exactly
	// what a fire is: an app-authored job the agent already agreed to — not a
	// user message, and emphatically not a scheduling request. The old shape
	// ('[scheduled routine · title] <prompt>') read like a message that merely
	// mentioned the instruction, and the agent's answer was to set the routine
	// up again instead of doing it.
	var wake strings.Builder
	fmt.Fprintf(&wake,
		"Internal background task due now. No user sent a message.\n"+
			"Task: %s\n"+
			"Instruction to execute now: %s\n"+
			"Perform it once and reply with only the useful user-facing result. Any time or recurrence wording describes why this task fired, not a request to schedule it again. Do not ask questions; this runs unattended.",
		t.Title, strings.TrimSpace(t.Prompt))
	if late > 0 {
		wake.WriteString("\n(Time note: this fired " + humanDelay(late) + lateLate(late) + " — factor that into how you execute it.)")
	}

	if t.Kind == Storage.KindRoutine {
		if late > sp.Window().Milliseconds() {
			// Older than the period that produced it — coalesce into the
			// next fire instead of running stale work.
			next, nerr := s.nextFire(sp, now, t)
			if nerr != nil {
				return nerr
			}
			if err := s.Core.DB.SetTaskSchedule(t.ID, t.ScheduleJSON, next); err != nil {
				return err
			}
			log.Printf("scheduler: routine %s missed %s ago, beyond its window — advanced", t.Title, humanDelay(late))
			return nil
		}
		next, nerr := s.nextFire(sp, now, t)
		if nerr != nil {
			return nerr
		}
		// Advance BEFORE firing: no path through a crash re-runs this fire.
		if err := s.Core.DB.SetTaskSchedule(t.ID, t.ScheduleJSON, next); err != nil {
			return err
		}
	}

	rid, uerr := uuid.NewV7()
	if uerr != nil {
		return uerr
	}
	runRowID := rid.String()
	res := s.Chat.SendScheduledWake(agentID, wake.String(), func(start Shared.SendResult) {
		if err := s.Core.DB.InsertScheduledRun(Storage.ScheduledRun{
			ID:        runRowID,
			TaskID:    t.ID,
			AgentID:   agentID,
			MessageID: start.AssistantMessageID,
			Status:    Storage.RunStarted,
			StartedAt: occurrenceAt,
		}); err != nil {
			log.Printf("scheduler: could not record started run for %s: %v", t.ID, err)
		}
		s.mu.Lock()
		if s.pending == nil {
			s.pending = map[string]pendingRun{}
		}
		s.pending[start.RunID] = pendingRun{taskID: t.ID, runID: runRowID, title: t.Title, agentID: agentID}
		s.mu.Unlock()
	})
	if !res.Ok {
		if t.Kind == Storage.KindRoutine {
			// The occurrence never started. Put the routine back where this sweep
			// found it so busy/offline retries cannot silently skip one fire.
			if err := s.Core.DB.SetTaskSchedule(t.ID, t.ScheduleJSON, occurrenceAt); err != nil {
				return fmt.Errorf("restore due routine after failed start: %w", err)
			}
		}
		code := ""
		if res.Error != nil {
			code = res.Error.Code
		}
		if code == string(Shared.CodeBusy) {
			// Nothing was started and the agent will free up shortly: keep the
			// task due, pause the whole engine briefly, do not count it as a
			// failure of this schedule.
			s.mu.Lock()
			s.lastBusyAt = time.Now()
			s.mu.Unlock()
			return fmt.Errorf("agent busy, will retry")
		}
		msg := "send failed"
		if res.Error != nil {
			msg = res.Error.Message
		}
		// Record the attempt so list_scheduled shows why nothing arrived, and
		// keep the task due — a reminder that never started is still owed.
		if rid, uerr := uuid.NewV7(); uerr == nil {
			if err := s.Core.DB.InsertScheduledRun(Storage.ScheduledRun{
				ID:          rid.String(),
				TaskID:      t.ID,
				AgentID:     agentID,
				Status:      Storage.RunError,
				Error:       msg,
				StartedAt:   now,
				CompletedAt: time.Now().UnixMilli(),
			}); err != nil {
				log.Printf("scheduler: could not record failed attempt for %s: %v", t.ID, err)
			}
		}
		_ = s.Core.DB.MarkTaskFired(t.ID, now, msg, false)
		wait := s.noteFailure(t.ID, time.Now())
		log.Printf("scheduler: %s failed (%s) — retrying in %s", t.Title, msg, wait)
		return nil
	}
	s.clearFailure(t.ID)

	// Reminders retire the moment their run has been started for real;
	// routines already advanced above.
	if t.Kind == Storage.KindReminder {
		if err := s.Core.DB.MarkTaskFired(t.ID, now, "", true); err != nil {
			return err
		}
	}
	log.Printf("scheduler: fired %s %q (late %s)", kindLabel, t.Title, humanDelay(late))
	return nil
}

// nextFire computes the following occurrence. The anchor is the fire we are
// handling, so interval schedules keep their cadence across restarts.
func (s *Service) nextFire(sp spec.Schedule, afterMS int64, t Storage.ScheduledTask) (int64, error) {
	anchor := t.NextRunAt
	if anchor <= 0 {
		anchor = t.CreatedAt
	}
	return sp.NextAfter(afterMS, anchor, time.Local)
}

// runFinished closes the loop when the agent run a schedule started reaches
// its final state: finalize the run row, refresh last_status, notify.
func (s *Service) runFinished(out servicechat.RunOutcome) {
	s.mu.Lock()
	p, ok := s.pending[out.RunID]
	delete(s.pending, out.RunID)
	s.mu.Unlock()
	if !ok {
		return
	}
	status, detail := Storage.RunSuccess, ""
	switch out.Status {
	case "success":
	default:
		status = Storage.RunError
		if out.Status == "cancelled" {
			detail = "cancelled before it finished"
		} else {
			detail = "the agent run failed"
		}
	}
	done := time.Now().UnixMilli()
	if err := s.Core.DB.FinishScheduledRun(p.runID, status, out.AssistantMessageID, detail, done); err != nil {
		log.Printf("scheduler: could not finalize run %s: %v", p.runID, err)
	}
	if err := s.Core.DB.MarkTaskFired(p.taskID, done, status, false); err != nil {
		log.Printf("scheduler: could not mark task %s fired: %v", p.taskID, err)
	}
	// The row now carries the run's outcome, which is what the panel shows.
	s.notifyChanged()
	// The agent just freed up. Anything that was deferred because it was busy
	// — the exact case of a routine coming due mid-conversation — should not
	// wait for the next timer tick.
	s.poke()
}

// lateLate is the qualifier a fire's lateness earns: within a minute is a
// rounding artefact worth naming, anything past that stands on its own.
func lateLate(lateMs int64) string {
	if lateMs < 60_000 {
		return ", under a minute, late"
	}
	return " late"
}

func humanDelay(ms int64) string {
	if ms <= 0 {
		return "0s"
	}
	d := time.Duration(ms) * time.Millisecond
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}
