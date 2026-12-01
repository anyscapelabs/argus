package Briefing

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
)

func TestFirstEligibleWeekdayAndMute(t *testing.T) {
	f := setup(t)
	f.clock = time.Date(2026, 11, 27, 15, 0, 0, 0, time.UTC)
	f.must(f.core.DB.SetAppSetting("briefing.setup_at", strconv.FormatInt(f.clock.UnixMilli(), 10)))
	f.goal("r")
	f.sweep()
	f.clock = f.clock.AddDate(0, 0, 1)
	f.sweep()
	if f.count(`SELECT count(*) FROM daily_briefings`) != 0 {
		t.Fatal("ran before setup or on a weekend")
	}
	f.clock = midnight(f.clock).AddDate(0, 0, 2).Add(8 * time.Hour)
	f.must(f.core.DB.SetAppSetting("muted_agent_ids", `["default"]`))
	f.sweep()
	d := f.today()
	if len(d.Rows) != 1 || d.Rows[0].Trigger != "scheduled" {
		t.Fatal(d)
	}
	card, e := f.Get(d.Rows[0].ID)
	f.must(e)
	if card.Content.Opening != firstOpening {
		t.Fatal(card.Content)
	}
	f.must(f.core.DB.SetAppSetting("muted_agent_ids", "[]"))
	f.sweep()
	if f.count(`SELECT count(*) FROM messages WHERE role='assistant'`) != 1 {
		t.Fatal("delivered muted notice twice")
	}
}

func TestRecoveryReplaysFrozenPackAtZeroAdditionalCost(t *testing.T) {
	f := setup(t)
	f.goal("r")
	f.clock = f.clock.Add(5 * time.Minute)
	f.sweep()
	id := f.today().Rows[0].ID
	d, e := f.Get(id)
	f.must(e)
	q := f.core.DB.SQL()
	_, e = q.Exec(`UPDATE daily_briefings SET status='writing',content_json='{}',cost_usd=.02 WHERE id=?`, id)
	f.must(e)
	_, e = q.Exec(`UPDATE responsibilities SET title='A different title'`)
	f.must(e)
	restored := New(f.core, nil, nil)
	restored.now = f.now
	restored.zone = f.zone
	restored.online = f.online
	restored.model = func(context.Context, string, string, string, float64) (string, float64, error) {
		t.Fatal("regenerated on restart")
		return "", 0, nil
	}
	defer restored.ServiceShutdown()
	f.must(restored.recover())
	_, e = restored.tick(f.ctx)
	f.must(e)
	got, e := restored.Get(id)
	f.must(e)
	row, e := Storage.ReadBriefing(q, id)
	f.must(e)
	if text(got.Content) != text(d.Content) || row.CostUSD != .02 || f.count(`SELECT count(*) FROM messages WHERE role='assistant'`) != 1 || got.Snapshot.Method != "recovered_template" {
		t.Fatal(got, row.CostUSD)
	}
	f.clock = f.clock.AddDate(0, 0, 91)
	f.must(f.core.DB.SetAppSetting("briefing.enabled", "false"))
	_, e = restored.tick(f.ctx)
	f.must(e)
	if f.count(`SELECT count(*) FROM briefing_items WHERE briefing_id=?`, id)+f.count(`SELECT count(*) FROM daily_briefings WHERE id=?`, id) != 0 {
		t.Fatal("expired snapshot survived")
	}
}

func TestSmallModelOnlyRefinesAmbiguousMailOnce(t *testing.T) {
	f := setup(t)
	f.must(f.core.DB.SaveModelSlot(Shared.SlotCheap, "test/small"))
	f.goal("r")
	f.collectors["gmail"] = func(context.Context, window) ([]Fact, error) {
		return []Fact{{Source: "gmail", Kind: "mail", Ref: "uncertain", Title: "Visit"}, {Source: "gmail", Kind: "mail", Ref: "bulk", Title: "Newsletter", Bulk: true}}, nil
	}
	var cheap, main int
	f.model = func(_ context.Context, ref, _, in string, left float64) (string, float64, error) {
		if ref == "test/small" {
			cheap++
			var a []struct{ ID string }
			f.must(json.Unmarshal([]byte(in), &a))
			if len(a) != 1 || strings.Contains(in, "Newsletter") || left > .005 {
				t.Fatal(a, left)
			}
			return fmt.Sprintf(`[{"id":%q,"score":0.87,"requires_response":true}]`, a[0].ID), .001, nil
		}
		main++
		return "", left, context.DeadlineExceeded
	}
	f.clock = f.clock.Add(5 * time.Minute)
	f.sweep()
	d, e := f.Get(f.today().Rows[0].ID)
	f.must(e)
	if cheap != 1 || main != 1 || len(d.Content.Attention) != 2 {
		t.Fatal(cheap, main, d)
	}
	var total float64
	f.must(f.core.DB.SQL().QueryRow(`SELECT sum(cost_usd) FROM daily_briefings`).Scan(&total))
	if total > dailyUSD+1e-9 {
		t.Fatal(total)
	}
}

func TestSwitchCancelsWriterBeforePurge(t *testing.T) {
	f := setup(t)
	f.goal("old")
	f.clock = f.clock.Add(5 * time.Minute)
	started := make(chan struct{})
	done := make(chan struct{})
	f.model = func(ctx context.Context, _, _, _ string, _ float64) (string, float64, error) {
		close(started)
		<-ctx.Done()
		return "", 0, ctx.Err()
	}
	go func() { defer close(done); _, _ = f.tick(f.ctx) }()
	<-started
	d := f.today()
	if len(d.Rows) != 1 || d.Rows[0].Status != "writing" {
		t.Fatal("saved briefing could not read during generation", d)
	}
	release := FenceTenant(f.Service)
	f.must(f.core.DB.PurgeAccountTables())
	release()
	<-done
	if f.count(`SELECT count(*) FROM daily_briefings`)+f.count(`SELECT count(*) FROM briefing_items`) != 0 {
		t.Fatal("old tenant work escaped purge")
	}
}
