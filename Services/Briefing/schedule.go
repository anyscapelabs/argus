package Briefing

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/anyscapelabs/argus/Services/Scheduler/spec"
	"github.com/anyscapelabs/argus/Services/Scheduler/wake"
	"github.com/anyscapelabs/argus/Storage"
)

var weekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}
var sources = []string{"responsibilities", "calendar", "gmail", "activity", "suggestions"}

type Preferences struct {
	Enabled   bool     `json:"enabled"`
	Time      string   `json:"time"`
	Days      []string `json:"days"`
	Sources   []string `json:"sources"`
	WhenEmpty string   `json:"when_empty"`
	Delivery  string   `json:"delivery"`
}

func settings(q Storage.RowsDB) (Preferences, error) {
	p := Preferences{true, "08:00", slices.Clone(weekdays[1:6]), slices.Clone(sources[:4]), "skip", "desktop"}
	rows, e := q.Query(`SELECT key,value FROM app_settings WHERE key IN ('briefing.enabled','briefing.time','briefing.days','briefing.sources','briefing.when_empty','briefing.delivery')`)
	if e != nil {
		return p, e
	}
	defer rows.Close()
	for rows.Next() {
		var k, v string
		if e = rows.Scan(&k, &v); e != nil {
			return p, e
		}
		list := []string{}
		if v != "" {
			list = strings.Split(v, ",")
		}
		switch k {
		case "briefing.enabled":
			p.Enabled = v == "true"
		case "briefing.time":
			p.Time = v
		case "briefing.days":
			p.Days = list
		case "briefing.sources":
			p.Sources = list
		case "briefing.when_empty":
			p.WhenEmpty = v
		case "briefing.delivery":
			p.Delivery = v
		}
	}
	return p, errors.Join(rows.Err(), p.validate())
}
func (p Preferences) validate() error {
	t, e := time.Parse("15:04", p.Time)
	if e != nil || t.Format("15:04") != p.Time {
		return errors.New("choose a local time in HH:MM format")
	}
	for _, l := range []struct{ v, allowed []string }{{p.Days, weekdays}, {p.Sources, sources}} {
		seen := map[string]bool{}
		for _, v := range l.v {
			if !slices.Contains(l.allowed, v) || seen[v] {
				return errors.New("invalid or repeated briefing option")
			}
			seen[v] = true
		}
	}
	if (p.WhenEmpty != "skip" && p.WhenEmpty != "nothing_urgent") || p.Delivery != "desktop" {
		return errors.New("unsupported briefing preference")
	}
	return nil
}
func (p Preferences) next(after time.Time) (time.Time, error) {
	if !p.Enabled || len(p.Days) == 0 {
		return time.Time{}, nil
	}
	sp := spec.Schedule{Freq: spec.FreqWeekly, Time: p.Time}
	for _, d := range p.Days {
		sp.Weekdays = append(sp.Weekdays, slices.Index(weekdays, d))
	}
	if slices.Equal(p.Days, weekdays[1:6]) {
		sp.Freq = spec.FreqWeekdays
	}
	// Let spec choose the recurrence on a civil calendar. Reattach the real
	// timezone to the result, so adding 24 hours never shifts 08:00 across DST.
	wall := time.Date(after.Year(), after.Month(), after.Day(), after.Hour(), after.Minute(), after.Second(), after.Nanosecond(), time.UTC)
	for {
		v, err := sp.NextAfter(wall.UnixMilli(), wall.UnixMilli(), time.UTC)
		if err != nil {
			return time.Time{}, err
		}
		wall = time.UnixMilli(v).UTC()
		at := time.Date(wall.Year(), wall.Month(), wall.Day(), wall.Hour(), wall.Minute(), 0, 0, after.Location())
		// In a spring-forward gap Go may resolve backwards. Use the first
		// corresponding clock time after the gap instead.
		if diff := 60*(wall.Hour()-at.Hour()) + wall.Minute() - at.Minute(); diff > 0 && diff <= 120 {
			at = at.Add(time.Duration(diff) * time.Minute)
		}
		if at.After(after) {
			return at, nil
		}
	}
}
func midnight(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}
func saveNext(q Storage.RowsDB, t time.Time) error {
	v := "0"
	if !t.IsZero() {
		v = strconv.FormatInt(t.UnixMilli(), 10)
	}
	return Storage.WriteAppSetting(q, "briefing.next_at", v)
}
func (s *Service) SaveSettings(p Preferences) error {
	if err := p.validate(); err != nil {
		return err
	}
	s.interrupt()
	s.gate.Lock()
	defer s.gate.Unlock()
	if !s.paired() {
		return errUnpaired
	}
	now := s.localNow()
	next, e := p.next(now)
	if e != nil {
		return e
	}
	e = s.core.DB.WithTx(func(tx *sql.Tx) error {
		for k, v := range map[string]string{"enabled": strconv.FormatBool(p.Enabled), "time": p.Time, "days": strings.Join(p.Days, ","), "sources": strings.Join(p.Sources, ","), "when_empty": p.WhenEmpty, "delivery": p.Delivery} {
			if err := Storage.WriteAppSetting(tx, "briefing."+k, v); err != nil {
				return err
			}
		}
		return saveNext(tx, next)
	})
	if e == nil {
		s.changed("")
		s.poke.Poke()
	}
	return e
}

func (s *Service) tick(ctx context.Context) (time.Duration, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	q := s.core.DB.SQL()
	p, e := settings(q)
	if e != nil {
		return wake.MaxSleep, e
	}
	if !s.paired() {
		return wake.MaxSleep, nil
	}
	now := s.localNow()
	if s.pruned != now.Format(time.DateOnly) {
		if _, e = q.Exec(`DELETE FROM daily_briefings WHERE created_at<?`, now.AddDate(0, 0, -retentionDays).UnixMilli()); e != nil {
			return wake.MaxSleep, e
		}
		s.pruned = now.Format(time.DateOnly)
		s.changed("")
	}
	if !p.Enabled || len(p.Days) == 0 {
		return wake.MaxSleep, nil
	}
	start := midnight(now).Add(-time.Millisecond)
	// Do not catch up an occurrence that predates initial pairing.
	if raw, ok, err := s.core.DB.GetAppSetting("briefing.setup_at"); err != nil {
		return wake.MaxSleep, err
	} else if ok {
		stamp, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			return wake.MaxSleep, err
		}
		if stamp > start.UnixMilli() {
			start = time.UnixMilli(stamp).In(now.Location())
		}
	}
	fire, e := p.next(start)
	if e != nil {
		return wake.MaxSleep, e
	}
	date := fire.Format(time.DateOnly)
	var id string
	e = q.QueryRow(`SELECT id FROM daily_briefings WHERE local_date=? AND trigger<>'manual'`, date).Scan(&id)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return wake.MaxSleep, e
	}
	if id == "" && !now.Before(fire) {
		kind := "scheduled"
		if now.Sub(fire) >= time.Minute {
			kind = "catch_up"
		}
		late := kind == "catch_up" && now.Hour() >= catchUpHour
		online := !late && s.online.Check()
		if !late && !online && now.Before(fire.Add(offlineGrace)) {
			return wake.OfflineRetry, s.rememberNext(fire)
		}
		if !online && !late {
			kind = "catch_up"
		}
		b, ok, err := s.claim(fire, kind, now)
		if err != nil {
			return wake.MaxSleep, err
		}
		if ok {
			if late {
				_, err = q.Exec(`UPDATE daily_briefings SET status='skipped',skip_reason='past_cutoff',generated_at=? WHERE id=?`, now.UnixMilli(), b.ID)
				s.changed(b.ID)
			} else {
				err = s.generate(ctx, b, p, online)
			}
			if err != nil {
				return wake.MaxSleep, err
			}
		}
		id = b.ID
	}
	if id != "" && !now.Before(fire) {
		if now.Hour() < catchUpHour || now.Sub(fire) < time.Minute {
			if e = s.deliver(id, now); e != nil {
				return wake.MaxSleep, e
			}
		}
		fire, e = p.next(fire)
		if e != nil {
			return wake.MaxSleep, e
		}
		id = ""
	}
	if e = s.rememberNext(fire); e != nil {
		return wake.MaxSleep, e
	}
	return wake.ClampSleep(fire.Sub(s.now())), nil
}

func (s *Service) rememberNext(at time.Time) error {
	old, _, e := s.core.DB.GetAppSetting("briefing.next_at")
	if e != nil || old == strconv.FormatInt(at.UnixMilli(), 10) {
		return e
	}
	if e = saveNext(s.core.DB.SQL(), at); e == nil {
		s.changed("")
	}
	return e
}
