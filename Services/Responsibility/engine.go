package Responsibility

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"

	"github.com/anyscapelabs/argus/Services/Chat"
	"github.com/anyscapelabs/argus/Services/Scheduler/spec"
	"github.com/anyscapelabs/argus/Services/Scheduler/wake"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
)

type claim struct {
	r        Storage.Responsibility
	run      Storage.Run
	reserved float64
}

func ceiling[T int | float64](custom, hard T) T {
	if custom > 0 {
		return min(custom, hard)
	}
	return hard
}
func millis(t time.Duration) int64 { return t.Milliseconds() }

var errSkip = errors.New("not eligible for a run")

func (s *Service) sweep() (time.Duration, error) {
	// Hold the tenant fence only for maintenance; workers acquire their own.
	done, err := s.enter()
	if err != nil {
		return wake.MaxSleep, nil
	}
	now := s.now()
	err = s.maintenance(now)
	done()
	if err != nil {
		return 0, err
	}
	if !s.online.Check() {
		return wake.OfflineRetry, nil
	}
	done, err = s.enter()
	if err != nil {
		return wake.MaxSleep, nil
	}
	if s.composio != nil && s.composio() != nil {
		// Google is Composio-only: events arrive through the router, not a
		// device-held Gmail token.
		if now.Sub(s.lastComposio) >= composioPollInterval {
			polled, e := s.pollComposioGmail(s.ctx)
			if polled {
				s.lastComposio = now
			}
			if e != nil {
				log.Printf("responsibility: Composio events unavailable: %v", e)
			}
		}
	} else if now.Sub(s.lastPoll) >= 5*time.Minute {
		polled, e := s.pollGmail(s.ctx)
		if polled {
			s.lastPoll = now
		}
		if e != nil {
			log.Printf("responsibility: Gmail history unavailable: %v", e)
		}
	}
	q := s.db().SQL()
	agents, err := Storage.RespIDs(q, `SELECT DISTINCT agent_id FROM responsibilities WHERE status IN ('active','waiting') AND next_run_at<=?`, now.UnixMilli())
	if err != nil {
		done()
		return 0, err
	}
	busy := []string{}
	for _, agent := range agents {
		if s.chat != nil && s.chat.IsBusy(agent) {
			busy = append(busy, agent)
		}
	}
	// Ignoring busy/budget-limited rows in the query prevents starvation when
	// one agent owns the earliest three. Skips leave next_run_at untouched.
	day := now.UTC().Format(time.DateOnly)
	ids, err := Storage.RespIDs(q, `SELECT id FROM responsibilities r WHERE status IN ('active','waiting') AND next_run_at<=? AND agent_id NOT IN (SELECT value FROM json_each(?)) AND (runs_day<>? OR (runs_today<min(?,coalesce(nullif(json_extract(budget_json,'$.max_runs_per_day'),0),?)) AND spend_today_usd<min(?,coalesce(nullif(json_extract(budget_json,'$.max_spend_per_day_usd'),0),?))-0.000000001)) AND NOT EXISTS(SELECT 1 FROM responsibility_runs u WHERE u.responsibility_id=r.id AND (u.ended_at IS NULL OR u.started_at>?)) ORDER BY next_run_at,id LIMIT ?`, now.UnixMilli(), jsonText(busy), day, MaxRunsPerDay, MaxRunsPerDay, MaxSpendPerResponsibilityPerDayUSD, MaxSpendPerResponsibilityPerDayUSD, now.Add(-MinGapMinutes*time.Minute).UnixMilli(), SweepBatchSize)
	done()
	if err != nil {
		return 0, err
	}
	for _, rid := range ids {
		if err = s.start(rid); err != nil && !errors.Is(err, errSkip) && !errors.Is(err, errDisabled) {
			return 0, err
		}
	}
	var next sql.NullInt64
	err = q.QueryRow(`SELECT min(next_run_at) FROM responsibilities WHERE status IN ('active','waiting') AND next_run_at>?`, now.UnixMilli()).Scan(&next)
	if next.Valid {
		return wake.ClampSleep(time.UnixMilli(next.Int64).Sub(now)), err
	}
	return wake.MaxSleep, err
}
func (s *Service) maintenance(now time.Time) error {
	q := s.db().SQL()
	rows, err := Storage.RespIDs(q, `SELECT id FROM responsibilities WHERE status NOT IN ('completed','cancelled') AND deadline_at<=?`, now.UnixMilli())
	if err != nil {
		return err
	}
	for _, id := range rows {
		if err = s.cancel(id, "deadline"); err != nil {
			return err
		}
	}
	rows, err = Storage.RespIDs(q, `SELECT id FROM responsibility_approvals WHERE status='pending' AND expires_at<=?`, now.UnixMilli())
	if err != nil {
		return err
	}
	for _, id := range rows {
		if err = s.expire(id); err != nil && !errors.Is(err, errSkip) {
			return err
		}
	}
	if now.UTC().Format(time.DateOnly) != s.lastPrune.UTC().Format(time.DateOnly) {
		if err = Storage.PruneResponsibilityHistory(q, now.AddDate(0, 0, -RetentionDays).UnixMilli(), KeepLastRunsPerResponsibility); err != nil {
			return err
		}
		s.lastPrune = now
	}
	return nil
}
func (s *Service) start(rid string) error {
	releaseTenant, err := s.enter()
	if err != nil {
		return err
	}
	launched := false
	defer func() {
		if !launched {
			releaseTenant()
		}
	}()
	r, err := Storage.ReadResponsibility(s.db().SQL(), rid)
	if err != nil {
		return err
	}
	runID := id("run_")
	ctx, cancel := context.WithTimeout(s.ctx, RunTimeoutSeconds*time.Second)
	s.mu.Lock()
	if s.draining.Load() || len(s.running) >= MaxConcurrentTotal {
		s.mu.Unlock()
		cancel()
		return errSkip
	}
	for _, f := range s.running {
		if f.agent == r.AgentID {
			s.mu.Unlock()
			cancel()
			return errSkip
		}
	}
	releaseAgent := func() {}
	if s.chat != nil {
		var ok bool
		releaseAgent, ok = Chat.ReserveSilent(s.chat, r.AgentID, runID)
		if !ok {
			s.mu.Unlock()
			cancel()
			return errSkip
		}
	}
	s.running[rid] = flight{r.AgentID, runID, cancel}
	s.mu.Unlock()
	release := func() { cancel(); s.mu.Lock(); delete(s.running, rid); s.mu.Unlock(); releaseAgent() }
	cl, err := s.claimDue(ctx, rid, runID)
	if err != nil || cl == nil {
		release()
		return err
	}
	launched = true
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer releaseTenant()
		defer release()
		data := map[string]any{"id": rid, "agent_id": r.AgentID, "run_id": runID}
		s.core.EmitEvent(Shared.EventResponsibilityRunStarted, data)
		defer s.core.EmitEvent(Shared.EventResponsibilityRunFinished, data)
		result := s.execute(ctx, *cl) // no transcript writes, including failure and approval proposals
		if err := result.finish(); err != nil {
			log.Printf("responsibility: closing run %s: %v", runID, err)
		}
	}()
	return nil
}

// Charge a reservation in the same commit as the lease and open run. A
// concurrent worker sees that money as unavailable. A crash retains the
// conservative charge; a normal finish refunds the unused part.
func (s *Service) claimDue(ctx context.Context, rid, runID string) (*claim, error) {
	var cl *claim
	err := s.change(rid, func(c *change) error {
		if ctx.Err() != nil || (c.from != Storage.RespActive && c.from != Storage.RespWaiting) || c.r.NextRunAt == nil || *c.r.NextRunAt > c.now {
			return errSkip
		}
		if c.r.DeadlineAt != nil && *c.r.DeadlineAt <= c.now {
			return c.move(Storage.RespCancelled, "deadline")
		}
		var recent bool
		if err := c.tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM responsibility_runs WHERE responsibility_id=? AND (ended_at IS NULL OR started_at>?))`, rid, c.now-millis(MinGapMinutes*time.Minute)).Scan(&recent); err != nil {
			return err
		}
		if recent {
			return errSkip
		}
		day := time.UnixMilli(c.now).UTC().Format(time.DateOnly)
		if c.r.RunsDay != day {
			c.r.RunsDay = day
			c.r.RunsToday = 0
			c.r.SpendTodayUSD = 0
		}
		dayLeft := ceiling(c.r.Budget.MaxSpendPerDayUSD, MaxSpendPerResponsibilityPerDayUSD) - c.r.SpendTodayUSD
		if c.r.RunsToday >= ceiling(c.r.Budget.MaxRunsPerDay, MaxRunsPerDay) || dayLeft < 1e-9 {
			return errSkip
		}
		var total, open float64
		if err := c.tx.QueryRow(`SELECT coalesce(sum(spend_today_usd),0) FROM responsibilities WHERE runs_day=?`, day).Scan(&total); err != nil {
			return err
		}
		left := MaxSpendPerAccountPerDayUSD - total
		if left < 1e-9 {
			if err := c.tx.QueryRow(`SELECT coalesce(sum(cost_usd),0) FROM responsibility_runs WHERE ended_at IS NULL`).Scan(&open); err != nil {
				return err
			}
			if open > 0 {
				return errSkip
			}
			return c.move(Storage.RespBlocked, "account_budget")
		}
		if c.from == Storage.RespWaiting {
			if err := c.move(Storage.RespActive, ""); err != nil {
				return err
			}
		}
		reserve := min(dayLeft, left, ceiling(c.r.Budget.MaxSpendPerRunUSD, MaxSpendPerRunUSD))
		triggers, err := Storage.RespTriggers(c.tx, rid)
		if err != nil {
			return err
		}
		triggerID := ""
		for _, t := range triggers {
			if !t.Active || t.Type != Storage.TriggerSchedule || t.At == nil || *t.At > c.now {
				continue
			}
			triggerID = t.ID
			sp, err := spec.Decode(t.ScheduleJSON)
			if err != nil {
				return err
			}
			var next *int64
			if sp.Freq != "" {
				n, err := sp.NextAfter(c.now, *t.At, time.Local)
				if err != nil {
					return err
				}
				next = &n
			}
			if _, err = c.tx.Exec(`UPDATE responsibility_triggers SET last_fired_at=?,at=?,active=? WHERE id=?`, c.now, next, next != nil, t.ID); err != nil {
				return err
			}
		}
		if triggerID == "" {
			if err := c.tx.QueryRow(`SELECT coalesce((SELECT id FROM responsibility_triggers WHERE responsibility_id=? AND type='event' AND last_fired_at IS NOT NULL ORDER BY last_fired_at DESC LIMIT 1),'')`, rid).Scan(&triggerID); err != nil {
				return err
			}
		}
		lease := c.now + millis(RunLeaseMinutes*time.Minute)
		c.r.NextRunAt = &lease
		c.r.RunsToday++
		c.r.SpendTodayUSD += reserve
		c.run = runID
		_, err = c.tx.Exec(`INSERT INTO responsibility_runs(id,responsibility_id,trigger_id,started_at,cost_usd) VALUES(?,?,?,?,?)`, runID, rid, triggerID, c.now, reserve)
		if err != nil {
			return err
		}
		cl = &claim{r: c.r, run: Storage.Run{ID: runID, ResponsibilityID: rid, StartedAt: c.now, TriggerID: triggerID}, reserved: reserve}
		cl.r.Version++
		return nil
	})
	return cl, err
}
