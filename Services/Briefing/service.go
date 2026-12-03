package Briefing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/anyscapelabs/argus/Services/Chat"
	"github.com/anyscapelabs/argus/Services/Location"
	"github.com/anyscapelabs/argus/Services/MCP"
	"github.com/anyscapelabs/argus/Services/Scheduler/wake"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const firstOpening = "Good morning. Here's what I've been taking care of."

type Service struct {
	core       *Shared.Core
	mcp        *MCP.Service
	ctx        context.Context
	stop       context.CancelFunc
	gate       sync.Mutex   // generation, schedule changes, and tenant purge are mutually exclusive
	readFence  sync.RWMutex // history can replay saved rows while today's writer is working
	jobMu      sync.Mutex
	cancelJob  context.CancelFunc
	wg         sync.WaitGroup
	poke       *wake.Poke
	online     *wake.Online
	now        func() time.Time
	zone       func() *time.Location
	paired     func() bool
	collectors map[string]collector
	reader     func(context.Context, string, string) (readTool, error)
	model      modelCall
	pruned     string
}

func New(core *Shared.Core, chat *Chat.Service, m *MCP.Service) *Service {
	s := &Service{core: core, mcp: m, now: time.Now, poke: wake.NewPoke(), online: wake.NewOnline()}
	s.ctx, s.stop = context.WithCancel(context.Background())
	s.zone = func() *time.Location {
		ctx, c := context.WithTimeout(s.ctx, 3*time.Second)
		defer c()
		z, e := time.LoadLocation(Location.Current(ctx, core.DB).Timezone)
		if e != nil {
			return time.Local
		}
		return z
	}
	s.paired = func() bool {
		var ok bool
		return core.DB != nil && core.DB.SQL().QueryRow(`SELECT EXISTS(SELECT 1 FROM account_entitlements)`).Scan(&ok) == nil && ok
	}
	s.reader = func(ctx context.Context, server, id string) (readTool, error) { return reader(ctx, m, server, id) }
	s.collectors = map[string]collector{"responsibilities": s.responsibilities, "activity": s.activity, "gmail": s.external("gmail"), "calendar": s.external("google-calendar")}
	if chat != nil {
		s.model = desktopCall(chat)
	}
	return s
}
func (s *Service) localNow() time.Time { return s.now().In(s.zone()) }
func (s *Service) changed(id string) {
	s.core.EmitEvent(Shared.EventBriefingUpdated, map[string]string{"id": id})
}
func FenceTenant(s *Service) func() {
	s.interrupt()
	s.gate.Lock()
	s.readFence.Lock()
	return func() { s.pruned = ""; s.readFence.Unlock(); s.gate.Unlock(); s.poke.Poke(); s.changed("") }
}
func (s *Service) interrupt() {
	s.jobMu.Lock()
	defer s.jobMu.Unlock()
	if s.cancelJob != nil {
		s.cancelJob()
	}
}
func (s *Service) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if err := s.core.Bootstrap(ctx); err != nil {
		return err
	}
	if err := s.recover(); err != nil {
		return err
	}
	s.core.OnEvent(func(n string, _ any) {
		if n == Shared.EventBriefingClock || n == Shared.EventIntegrationsChanged {
			s.poke.Poke()
		}
	})
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for s.ctx.Err() == nil {
			d, e := s.tick(s.ctx)
			if e != nil {
				log.Printf("briefing schedule: %v", e)
				d = wake.MaxSleep
			}
			s.poke.Sleep(s.ctx, d)
		}
	}()
	return nil
}
func (s *Service) ServiceShutdown() error {
	s.stop()
	s.wg.Wait()
	s.gate.Lock()
	s.gate.Unlock()
	return nil
}
func (s *Service) claim(fire time.Time, trigger string, now time.Time) (Storage.DailyBriefing, bool, error) {
	b := Storage.DailyBriefing{ID: "brief_" + uuid.NewString(), LocalDate: fire.Format(time.DateOnly), Timezone: fire.Location().String(), DueAt: fire.UnixMilli(), CreatedAt: now.UnixMilli(), Trigger: trigger}
	ok, e := Storage.ClaimBriefing(s.core.DB.SQL(), b, manualLimit)
	return b, ok, e
}
func (s *Service) recover() error {
	q := s.core.DB.SQL()
	_, e := q.Exec(`UPDATE daily_briefings SET status='failed',skip_reason='interrupted' WHERE status IN ('pending','collecting')`)
	if e != nil {
		return e
	}
	ids, e := Storage.RespIDs(q, `SELECT id FROM daily_briefings WHERE status='writing'`)
	if e != nil {
		return e
	}
	for _, id := range ids {
		b, e := Storage.ReadBriefing(q, id)
		if e != nil {
			return e
		}
		var snap Snapshot
		if e = json.Unmarshal([]byte(b.SnapshotJSON), &snap); e != nil {
			return e
		}
		snap.Method = "recovered_template"
		if len(snap.Pack) == 0 && snap.EmptyPolicy == "skip" {
			if e = s.skipEmpty(b, snap); e != nil {
				return e
			}
			continue
		}
		if e = s.finish(b, snap, template(snap), "ready", "", b.ModelRef); e != nil {
			return e
		}
	}
	return nil
}
func (s *Service) generate(ctx context.Context, b Storage.DailyBriefing, p Preferences, online bool) (err error) {
	ctx, cancel := context.WithCancel(ctx)
	s.jobMu.Lock()
	s.cancelJob = cancel
	s.jobMu.Unlock()
	defer func() { cancel(); s.jobMu.Lock(); s.cancelJob = nil; s.jobMu.Unlock() }()
	q := s.core.DB.SQL()
	defer func() {
		if err != nil {
			_, _ = q.Exec(`UPDATE daily_briefings SET status='failed',skip_reason='generation_failed' WHERE id=? AND status IN ('pending','collecting','writing')`, b.ID)
			s.changed(b.ID)
		}
	}()
	if _, err = q.Exec(`UPDATE daily_briefings SET status='collecting' WHERE id=?`, b.ID); err != nil {
		return err
	}
	s.changed(b.ID)
	z, e := time.LoadLocation(b.Timezone)
	if e != nil {
		return e
	}
	day := time.UnixMilli(b.DueAt).In(z)
	now := time.UnixMilli(b.CreatedAt).In(z)
	w := window{now.Add(-24 * time.Hour), now, day, now}
	var last *int64
	if e = q.QueryRow(`SELECT max(json_extract(snapshot_json,'$.through')) FROM daily_briefings WHERE id<>? AND (status='ready' OR (status='skipped' AND skip_reason='empty')) AND (?='manual' OR trigger<>'manual')`, b.ID, b.Trigger).Scan(&last); e != nil {
		return e
	}
	if last != nil {
		w.since = time.UnixMilli(*last).In(z)
	}
	fs, unavailable := s.collect(ctx, w, p)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	snap := Snapshot{Since: w.since.UnixMilli(), Through: w.end.UnixMilli(), Unavailable: unavailable, Opening: "Good morning.", EmptyPolicy: p.WhenEmpty}
	first, _, e := s.core.DB.GetAppSetting("briefing.first_done")
	if e != nil {
		return e
	}
	if first != "true" {
		snap.Opening = firstOpening
	}
	for i := range fs {
		f := &fs[i]
		score(f, day)
		if b.Trigger == "manual" {
			var shown bool
			e = q.QueryRow(`SELECT EXISTS(SELECT 1 FROM briefing_items i JOIN daily_briefings b ON b.id=i.briefing_id WHERE b.local_date=? AND i.id=? AND i.included AND json_extract(i.fact_json,'$.title')=? AND coalesce(json_extract(i.fact_json,'$.detail'),'')=? AND coalesce(json_extract(i.fact_json,'$.at'),0)=?)`, b.LocalDate, f.ID, f.Title, f.Detail, f.At).Scan(&shown)
			if e != nil {
				return e
			}
			if shown {
				f.Score = 0
				f.Signals.Novelty = 0
				f.Reasons = append(f.Reasons, "already_shown")
			}
		}
	}
	if online {
		s.refineMail(ctx, b.ID, fs)
	}
	makePack(fs, p, &snap)
	e = s.core.DB.WithTx(func(tx *sql.Tx) error {
		for _, f := range fs {
			if _, err := tx.Exec(`INSERT INTO briefing_items(briefing_id,id,source,source_ref,fact_json,score,reasons_json,included) VALUES(?,?,?,?,?,?,?,?)`, b.ID, f.ID, f.Source, f.Ref, text(f), f.Score, text(f.Reasons), f.Included); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE daily_briefings SET status='writing',snapshot_json=?,item_count=? WHERE id=?`, text(snap), len(snap.Pack), b.ID)
		return err
	})
	if e != nil {
		return e
	}
	if len(snap.Pack) == 0 && p.WhenEmpty == "skip" {
		return s.skipEmpty(b, snap)
	}
	c, ref := s.write(ctx, b, &snap, online)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return s.finish(b, snap, c, "ready", "", ref)
}
func (s *Service) skipEmpty(b Storage.DailyBriefing, snap Snapshot) error {
	reason := "empty"
	if len(snap.Unavailable) > 0 {
		reason = "sources_unavailable"
	}
	return s.finish(b, snap, template(snap), "skipped", reason, "")
}
func (s *Service) finish(b Storage.DailyBriefing, snap Snapshot, c Content, status, reason, ref string) error {
	var body string
	if status == "ready" {
		if e := validate(snap, c); e != nil {
			return e
		}
		body = conversation(c)
	}
	e := s.core.DB.WithTx(func(tx *sql.Tx) error {
		if _, e := tx.Exec(`UPDATE daily_briefings SET status=?,skip_reason=?,snapshot_json=?,content_json=?,chat_text=?,model_ref=?,generated_at=? WHERE id=?`, status, reason, text(snap), text(c), body, ref, s.now().UnixMilli(), b.ID); e != nil {
			return e
		}
		if status == "ready" {
			return Storage.WriteAppSetting(tx, "briefing.first_done", "true")
		}
		return nil
	})
	if e == nil {
		s.changed(b.ID)
	}
	return e
}
func (s *Service) deliver(id string, now time.Time) error {
	var published, quiet bool
	err := s.core.DB.WithTx(func(tx *sql.Tx) error {
		b, e := Storage.ReadBriefing(tx, id)
		if e != nil {
			return e
		}
		if b.Status != "ready" || b.ChatMessageID != "" {
			return nil
		}
		var c Content
		if e = json.Unmarshal([]byte(b.ContentJSON), &c); e != nil {
			return e
		}
		body := b.ChatText
		if body == "" {
			body = conversation(c)
		}
		if body == "" {
			return errors.New("ready briefing has no message")
		}
		if e = Storage.AppendAssistantText(tx, "default", id, body, now.UnixMilli()); e != nil {
			return e
		}
		quiet = len(c.Attention) == 0 && c.Empty != ""
		_, e = tx.Exec(`UPDATE daily_briefings SET chat_message_id=id,chat_text=?,notification_claimed=1,notified_at=? WHERE id=?`, body, now.UnixMilli(), id)
		published = e == nil
		return e
	})
	if err == nil && published {
		s.core.MessageReceived("default", id, Shared.BriefingArrival, quiet)
		s.changed(id)
	}
	return err
}

func (s *Service) BriefNow() (string, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	p, e := settings(s.core.DB.SQL())
	if e != nil {
		return "", e
	}
	now := s.localNow()
	if !s.paired() || !p.Enabled || !slices.Contains(p.Days, weekdays[now.Weekday()]) {
		return "", errors.New("briefings are off for this account or day")
	}
	b, ok, e := s.claim(now, "manual", now)
	if e != nil {
		return "", e
	}
	if !ok {
		return "", errors.New("three manual briefings already requested today")
	}
	if e = s.generate(s.ctx, b, p, s.online.Check()); e == nil {
		e = s.deliver(b.ID, s.now())
	}
	return b.ID, e
}
