package Briefing

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/anyscapelabs/argus/Services/Scheduler/wake"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
)

type fixture struct {
	*Service
	t     *testing.T
	clock time.Time
}

func setup(t *testing.T) *fixture {
	t.Helper()
	db, e := Storage.Open(filepath.Join(t.TempDir(), "argus.db"))
	if e != nil {
		t.Fatal(e)
	}
	s := New(&Shared.Core{DB: db}, nil, nil)
	f := &fixture{s, t, time.Date(2026, 11, 30, 7, 55, 0, 0, time.UTC)}
	s.now = func() time.Time { return f.clock }
	s.zone = func() *time.Location { return f.clock.Location() }
	s.online = wake.NewOnlineWithProber(func() bool { return true })
	f.must(db.SaveAccountEntitlements(`{}`, 1))
	t.Cleanup(func() { s.ServiceShutdown(); db.Close() })
	return f
}
func (f *fixture) must(e error) {
	f.t.Helper()
	if e != nil {
		f.t.Fatal(e)
	}
}
func (f *fixture) sweep() { f.t.Helper(); _, e := f.tick(context.Background()); f.must(e) }
func (f *fixture) count(q string, args ...any) int {
	f.t.Helper()
	var n int
	f.must(f.core.DB.SQL().QueryRow(q, args...).Scan(&n))
	return n
}
func (f *fixture) today() Day { f.t.Helper(); d, e := f.Today(); f.must(e); return d }
func (f *fixture) goal(id string) {
	f.t.Helper()
	due := f.clock.Add(time.Hour).UnixMilli()
	f.must(Storage.InsertResponsibility(f.core.DB.SQL(), Storage.Responsibility{ID: id, AgentID: "default", Title: "Review John's quotation", Goal: "Review the quotation", Status: "active", DeadlineAt: &due, CreatedAt: f.clock.UnixMilli(), UpdatedAt: f.clock.UnixMilli()}))
}

func TestWallClockSchedule(t *testing.T) {
	for _, tt := range []struct{ zone, start, want string }{{"America/New_York", "2026-03-06 09:00", "2026-03-09 08:00 EDT"}, {"America/New_York", "2026-10-30 09:00", "2026-11-02 08:00 EST"}, {"Asia/Kathmandu", "2026-11-28 08:00", "2026-11-30 08:00 +0545"}} {
		z, e := time.LoadLocation(tt.zone)
		if e != nil {
			t.Fatal(e)
		}
		start, e := time.ParseInLocation("2006-01-02 15:04", tt.start, z)
		if e != nil {
			t.Fatal(e)
		}
		p := Preferences{Enabled: true, Time: "08:00", Days: weekdays[1:6]}
		next, e := p.next(start)
		if e != nil || next.Format("2006-01-02 15:04 MST") != tt.want {
			t.Errorf("%s: got %v (%v), want %s", tt.zone, next, e, tt.want)
		}
	}
}
func TestNoEarlyPreparationAndExactlyOnceDelivery(t *testing.T) {
	f := setup(t)
	f.goal("r1")
	f.clock = f.clock.Add(-time.Minute)
	f.sweep()
	if len(f.today().Rows) != 0 {
		t.Fatal("prepared too early")
	}
	f.clock = f.clock.Add(time.Minute)
	f.sweep()
	if len(f.today().Rows) != 0 {
		t.Fatal("prepared before due")
	}
	f.clock = f.clock.Add(5 * time.Minute)
	f.sweep()
	d := f.today()
	if len(d.Rows) != 1 || d.Rows[0].Status != "ready" || f.count(`SELECT count(*) FROM messages WHERE role='assistant'`) != 1 {
		t.Fatalf("due: %+v %v", d, f.count(`SELECT count(*) FROM messages WHERE role='assistant'`))
	}
	b, e := f.Get(d.Rows[0].ID)
	f.must(e)
	if b.Content.Opening != firstOpening {
		t.Fatal(b.Content)
	}
	f.clock = f.clock.Add(time.Minute)
	f.sweep()
	f.must(f.recover())
	f.sweep()
	if f.count(`SELECT count(*) FROM messages WHERE role='assistant'`) != 1 || f.count(`SELECT count(*) FROM messages WHERE id=? AND role='assistant'`, d.Rows[0].ID) != 1 || len(f.today().Rows) != 1 {
		t.Fatal("generated or notified twice")
	}
	f.must(f.MarkRead(b.Summary.ID))
	if !f.today().Rows[0].Read {
		t.Fatal("unread after opening")
	}
}
func TestMissedAndOffline(t *testing.T) {
	f := setup(t)
	f.clock = f.clock.Add(155 * time.Minute)
	f.goal("r")
	f.must(f.core.DB.SetAppSetting("briefing.first_done", "true"))
	f.sweep()
	rows := f.today().Rows
	if len(rows) != 1 || rows[0].Trigger != "catch_up" {
		t.Fatal(rows)
	}
	d, e := f.Get(rows[0].ID)
	f.must(e)
	if d.Content.Opening != "Good morning." {
		t.Fatal(d.Content)
	}
	// A briefing missed by hours is still owed: it fires late the same day
	// instead of being skipped as past a cutoff.
	f.clock = midnight(f.clock).AddDate(0, 0, 1).Add(15 * time.Hour)
	f.sweep()
	if d := f.today(); len(d.Rows) != 1 || d.Rows[0].Status != "ready" || f.count(`SELECT count(*) FROM messages WHERE role='assistant'`) != 2 {
		t.Fatal(d)
	}
	// Offline: wait, never generate from stale evidence.
	f.clock = midnight(f.clock).AddDate(0, 0, 1).Add(8 * time.Hour)
	f.online = wake.NewOnlineWithProber(func() bool { return false })
	delay, e := f.tick(f.ctx)
	f.must(e)
	if delay != wake.OfflineRetry || len(f.today().Rows) != 0 {
		t.Fatal("did not wait offline")
	}
	f.clock = f.clock.Add(2 * time.Hour)
	f.sweep()
	if len(f.today().Rows) != 0 {
		t.Fatal("generated while still offline")
	}
	// The moment connectivity returns, the missed briefing fires.
	f.online = wake.NewOnlineWithProber(func() bool { return true })
	f.sweep()
	if len(f.today().Rows) != 1 || f.count(`SELECT count(*) FROM messages WHERE role='assistant'`) != 3 {
		t.Fatal("no catch-up when back online")
	}
}
func TestCompetingClaimsAndSettings(t *testing.T) {
	f := setup(t)
	ch := make(chan bool, 2)
	for _, kind := range []string{"scheduled", "catch_up"} {
		go func() {
			_, ok, e := f.claim(f.clock, kind, f.clock)
			if e != nil {
				t.Error(e)
			}
			ch <- ok
		}()
	}
	if a, b := <-ch, <-ch; a == b {
		t.Fatalf("claims: %v %v", a, b)
	}
	v, e := f.Settings()
	f.must(e)
	p := v.Preferences
	p.Time = "11:30"
	p.Days = []string{"tue"}
	f.must(f.SaveSettings(p))
	v, e = f.Settings()
	f.must(e)
	if at := time.UnixMilli(v.NextAt).UTC(); at.Weekday() != time.Tuesday || at.Hour() != 11 || at.Minute() != 30 {
		t.Fatal(at)
	}
	p.Enabled = false
	f.must(f.SaveSettings(p))
	if _, e = f.BriefNow(); e == nil {
		t.Fatal("disabled manual")
	}
}
