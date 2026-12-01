package Briefing

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"
)

type window struct{ since, now, day, end time.Time }
type collector func(context.Context, window) ([]Fact, error)

func (s *Service) collect(ctx context.Context, w window, p Preferences) ([]Fact, []string) {
	return s.collectWithin(ctx, w, p, sourceTimeout, collectTimeout)
}

func (s *Service) collectWithin(ctx context.Context, w window, p Preferences, perSource, total time.Duration) ([]Fact, []string) {
	// All four start together. Stop waiting even for a connector that ignores
	// cancellation. Late results have no route to the database or frontend.
	ctx, cancel := context.WithTimeout(ctx, min(perSource, total))
	defer cancel()
	type result struct {
		name string
		fs   []Fact
		err  error
	}
	ch := make(chan result, 4)
	pending := map[string]bool{}
	for name, fn := range s.collectors {
		if !slices.Contains(p.Sources, name) {
			continue
		}
		pending[name] = true
		go func() {
			fs, e := fn(ctx, w)
			ch <- result{name, fs, e}
		}()
	}
	var fs []Fact
	var failed []string
	for len(pending) > 0 {
		select {
		case r := <-ch:
			delete(pending, r.name)
			fs = append(fs, r.fs...)
			if r.err != nil {
				failed = append(failed, r.name)
			}
		case <-ctx.Done():
			for k := range pending {
				failed = append(failed, k)
			}
			clear(pending)
		}
	}
	sort.Strings(failed)
	return fs, failed
}

func (s *Service) responsibilities(ctx context.Context, w window) ([]Fact, error) {
	rows, e := s.core.DB.SQL().QueryContext(ctx, `SELECT id,agent_id,title,status,coalesce(deadline_at,0),coalesce(completed_at,0),updated_at,coalesce(json_extract(progress_json,'$.done'),0),coalesce(json_extract(progress_json,'$.target'),0) FROM responsibilities WHERE status IN ('active','waiting','waiting_approval','blocked') OR (status='completed' AND completed_at>? AND completed_at<=?) ORDER BY updated_at DESC,id`, w.since.UnixMilli(), w.now.UnixMilli())
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []Fact
	for rows.Next() {
		var id, agent, title, st string
		var at, completed, updated int64
		var done, target int
		if e = rows.Scan(&id, &agent, &title, &st, &at, &completed, &updated, &done, &target); e != nil {
			return nil, e
		}
		f := Fact{Source: "responsibility", Ref: id, Title: clip(title, 160), Kind: st, At: at, Link: Link{Kind: "responsibility", ID: id, Agent: agent}}
		switch {
		case st == "completed":
			f.Detail = "Completed since your last briefing."
		case st == "waiting_approval":
			f.Detail = "Waiting for your approval."
		case st == "blocked":
			f.Detail = "This needs your attention before work can continue."
		case at > 0 && at < midnight(w.day).UnixMilli():
			f.Kind = "overdue"
			f.Detail = "The deadline has passed."
		case at > 0 && at < midnight(w.day).AddDate(0, 0, 1).UnixMilli():
			f.Kind = "due_today"
			f.Detail = "Due today."
		case done > 0 && updated > w.since.UnixMilli():
			f.Kind = "progress"
			f.Detail = fmt.Sprintf("%d of %d complete.", done, target)
		default:
			continue
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
func (s *Service) activity(ctx context.Context, w window) ([]Fact, error) {
	rows, e := s.core.DB.SQL().QueryContext(ctx, `SELECT * FROM (
	 SELECT 'sent' kind,a.id ref,coalesce(json_extract(a.request_json,'$.subject'),'Email') title,'gmail' link,coalesce(nullif(rec.thread_id,''),rec.message_id) target,a.agent_id agent,rec.recorded_at at FROM actions a JOIN action_receipts rec ON rec.action_id=a.id WHERE a.kind='email_send' AND rec.message_id<>''
	 UNION ALL SELECT 'document',id,title,'artifact',id,agent_id,created_at FROM artifacts
	 UNION ALL SELECT 'goal_done',u.id,r.title,'responsibility',r.id,r.agent_id,u.ended_at FROM responsibility_runs u JOIN responsibilities r ON r.id=u.responsibility_id WHERE u.stop_reason='completed' AND r.status='completed' AND u.ended_at IS NOT NULL
	 UNION ALL SELECT 'routine_done',u.id,t.title,'routine',t.id,t.agent_id,u.completed_at FROM scheduled_runs u JOIN scheduled_tasks t ON u.task_id=t.id WHERE u.status='success') WHERE at>? AND at<=? ORDER BY at DESC,ref LIMIT ?`, w.since.UnixMilli(), w.now.UnixMilli(), maxActivity)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []Fact
	for rows.Next() {
		f := Fact{Source: "activity"}
		if e = rows.Scan(&f.Kind, &f.Ref, &f.Title, &f.Link.Kind, &f.Link.ID, &f.Link.Agent, &f.At); e != nil {
			return nil, e
		}
		f.Title = clip(f.Title, 160)
		if f.Link.Kind == "gmail" {
			f.Link.URL = gmailURL("", f.Link.ID)
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
