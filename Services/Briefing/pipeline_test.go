package Briefing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/anyscapelabs/argus/Storage"
)

func TestConnectedSourcesAndReceiptProof(t *testing.T) {
	f := setup(t)
	q := f.core.DB.SQL()
	for _, c := range []string{"gmail", "google-calendar"} {
		f.must(Storage.CreateMCPConnection(q, Storage.MCPConnection{ID: c, ServerID: c, AccountEmail: "me@example.com"}))
	}
	f.goal("r1")
	at := f.clock.Add(-time.Hour).UnixMilli()
	for _, id := range []string{"sent", "unconfirmed"} {
		f.must(Storage.CreateAction(q, Storage.Action{ID: id, Kind: "email_send", AgentID: "default", OpID: id, ConnectionID: "gmail", RequestJSON: `{"subject":"Quotation","to":["john@example.com"]}`, Status: "succeeded", CreatedAt: at, UpdatedAt: at}))
	}
	f.must(Storage.RecordActionReceipt(q, Storage.ActionReceipt{ActionID: "sent", ThreadID: "john", MessageID: "proof", RecordedAt: at}))
	p, e := settings(q)
	f.must(e)
	p.Sources = append(p.Sources, "suggestions")
	f.must(f.SaveSettings(p))
	f.reader = func(_ context.Context, server, id string) (readTool, error) {
		if server != id {
			t.Error("wrong account")
		}
		return func(_ context.Context, op string, args map[string]any, out any) error {
			switch op {
			case "events":
				return context.DeadlineExceeded
			case "search":
				if !strings.Contains(args["q"].(string), "in:inbox is:unread after:") || args["maxResults"].(int) > 50 {
					t.Error(args)
				}
				return json.Unmarshal([]byte(`{"messages":[{"id":"g1","threadId":"john"},{"id":"g2","threadId":"promo"}]}`), out)
			case "thread":
				if args["format"] != "metadata" {
					t.Error(args)
				}
				headers := `{"name":"From","value":"John <john@example.com>"},{"name":"Subject","value":"Re: quotation"}`
				if args["id"] == "promo" {
					headers += `,{"name":"List-Unsubscribe","value":"unsubscribe"}`
				}
				return json.Unmarshal([]byte(fmt.Sprintf(`{"messages":[{"labelIds":["SENT"]},{"id":%q,"internalDate":%q,"snippet":"Can you do Friday?","labelIds":["INBOX","UNREAD"],"payload":{"body":{"data":"PRIVATE_FULL_BODY"},"headers":[%s]}}]}`, args["id"], fmt.Sprint(at), headers)), out)
			default:
				t.Errorf("unexpected connector operation %q", op)
				return errors.New("unexpected tool")
			}
		}, nil
	}
	calls := 0
	f.model = func(_ context.Context, _, _, pack string, _ float64) (string, float64, error) {
		calls++
		if strings.Contains(pack, "PRIVATE_FULL_BODY") {
			t.Error("full body sent to model")
		}
		return `{"opening":"Invented"}`, .001, nil
	}
	f.clock = f.clock.Add(5 * time.Minute)
	f.sweep()
	d, e := f.Get(f.today().Rows[0].ID)
	f.must(e)
	if !slices.Contains(d.Snapshot.Unavailable, "calendar") || d.Snapshot.HandledCount != 1 || d.Snapshot.Method != "template" || calls != 2 {
		t.Fatalf("snapshot %+v calls %d", d.Snapshot, calls)
	}
	var offer string
	for _, item := range d.Facts {
		switch item.Ref {
		case "gmail:john":
			if item.Score < keepScore || !item.Known || !item.Included || !item.Started || item.LastSent {
				t.Fatal(item)
			}
			offer = item.ID
		case "gmail:promo":
			if item.Score > .2 || item.Included {
				t.Fatal(item)
			}
		case "unconfirmed":
			t.Fatal("send counted without receipt")
		}
	}
	if offer == "" || !strings.Contains(text(d.Content.Noticed), "draft_reply") || strings.Contains(text(d), "PRIVATE_FULL_BODY") {
		t.Fatal(d)
	}
	if _, e = f.DraftOffer(d.Summary.ID, offer, "follow_up"); e == nil {
		t.Fatal("substituted offer accepted")
	}
	chatMessages := f.count(`SELECT count(*) FROM messages`)
	a, e := f.DraftOffer(d.Summary.ID, offer, "draft_reply")
	f.must(e)
	again, e := f.DraftOffer(d.Summary.ID, offer, "draft_reply")
	f.must(e)
	if again != a || f.count(`SELECT count(*) FROM responsibilities WHERE id=? AND status='draft' AND next_run_at IS NULL`, a) != 1 || f.count(`SELECT count(*) FROM messages`) != chatMessages || f.count(`SELECT count(*) FROM responsibility_runs`) != 0 {
		t.Fatal("offer ran work or wrote chat")
	}
	f.clock = f.clock.Add(5 * time.Minute)
	f.sweep()
	f.sweep()
	if calls != 2 || f.count(`SELECT count(*) FROM messages WHERE role='assistant'`) != 1 {
		t.Fatal("replayed external work")
	}
}
func TestQuietDayAndSourceTimeout(t *testing.T) {
	f := setup(t)
	f.model = func(context.Context, string, string, string, float64) (string, float64, error) {
		t.Fatal("paid for a quiet day")
		return "", 0, nil
	}
	f.clock = f.clock.Add(5 * time.Minute)
	f.sweep()
	if d := f.today(); len(d.Rows) != 1 || d.Rows[0].Reason != "empty" || f.count(`SELECT count(*) FROM messages WHERE role='assistant'`) != 0 {
		t.Fatal(d)
	}
	p, e := settings(f.core.DB.SQL())
	f.must(e)
	p.WhenEmpty = "nothing_urgent"
	f.must(f.SaveSettings(p))
	f.clock = f.clock.AddDate(0, 0, 1).Add(5 * time.Minute)
	f.sweep()
	if d := f.today(); d.Rows[0].Status != "ready" || f.count(`SELECT count(*) FROM messages WHERE role='assistant'`) != 1 {
		t.Fatal(d)
	}
	release := make(chan struct{})
	defer close(release)
	f.collectors = map[string]collector{"gmail": func(context.Context, window) ([]Fact, error) { <-release; return nil, nil }, "activity": func(context.Context, window) ([]Fact, error) { return []Fact{{Kind: "document"}}, nil }}
	fs, bad := f.collectWithin(f.ctx, window{}, p, 50*time.Millisecond, time.Second)
	if len(fs) != 1 || !slices.Equal(bad, []string{"gmail"}) {
		t.Fatal(fs, bad)
	}
}

func TestCalendarChangesAndCancellations(t *testing.T) {
	now := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	w := window{now.Add(-24 * time.Hour), now, now, now}
	calls := 0
	fs, e := calendar(context.Background(), connection{"c", "me@example.com"}, func(_ context.Context, op string, args map[string]any, out any) error {
		calls++
		if op != "events" || args["showDeleted"] != true || args["timeMax"] != w.end.Format(time.RFC3339) {
			t.Fatal(args)
		}
		raw := `{"items":[{"id":"review","summary":"Project review","start":{"dateTime":"2026-11-30T07:00:00Z"},"attendees":[{"displayName":"John"}]}]}`
		if args["updatedMin"] != nil {
			raw = `{"items":[{"id":"cancel","summary":"Budget review","updated":"2026-11-30T07:10:00Z","status":"cancelled"}]}`
		}
		return json.Unmarshal([]byte(raw), out)
	}, w, new(maxEvents))
	if e != nil || calls != 2 || len(fs) != 2 || fs[1].Kind != "event_cancelled" || !strings.Contains(fs[0].Detail, "John") {
		t.Fatal(fs, e)
	}
	score(&fs[0], now)
	if fs[0].Score != .8 {
		t.Fatal(fs[0])
	}
	fs[0].At = now.AddDate(0, 0, 21).UnixMilli()
	score(&fs[0], now)
	if fs[0].Score != .08 {
		t.Fatal(fs[0])
	}
}

func TestAuditOneHundredSavedDays(t *testing.T) {
	f := setup(t)
	q := f.core.DB.SQL()
	p, e := settings(q)
	f.must(e)
	p.Sources = append(p.Sources, "suggestions")
	calls := 0
	f.model = func(_ context.Context, _, _, input string, _ float64) (string, float64, error) {
		calls++
		var in struct {
			Opening string
			Facts   []Evidence `json:"quoted_facts"`
		}
		if e := json.Unmarshal([]byte(input), &in); e != nil {
			return "", 0, e
		}
		c := template(Snapshot{Pack: in.Facts, Opening: in.Opening})
		slices.Reverse(c.Attention)
		return text(c), .001, nil
	}
	for day := 0; day < 100; day++ {
		f.clock = f.clock.AddDate(0, 0, 1)
		f.collectors = map[string]collector{"gmail": func(context.Context, window) ([]Fact, error) {
			var a []Fact
			for i := 0; i < 9; i++ {
				a = append(a, Fact{Source: "gmail", Ref: fmt.Sprintf("%d-%d", day, i), Kind: "mail", Title: fmt.Sprintf("Quotation %d", i), Started: true, Snippet: "Due Friday?", Sender: "John", Link: Link{Kind: "gmail", ID: "thread"}})
			}
			return a, nil
		}, "activity": func(context.Context, window) ([]Fact, error) {
			return []Fact{{Source: "activity", Ref: "act1", Kind: "sent", Title: "Quotation"}, {Source: "activity", Ref: "act2", Kind: "sent", Title: "Quotation"}}, nil
		}}
		b, ok, e := f.claim(f.clock, "scheduled", f.clock)
		f.must(e)
		if !ok {
			t.Fatal("missed a fixture day")
		}
		f.must(f.generate(f.ctx, b, p, true))
		d, e := f.Get(b.ID)
		f.must(e)
		if d.Snapshot.Method != "model" || len(d.Content.Attention) != 7 || d.Snapshot.HandledCount != 2 || len(d.Content.Noticed) > 2 {
			t.Fatal(d)
		}
		used := map[string]bool{}
		for _, section := range [][]Line{d.Content.Attention, d.Content.Handled, d.Content.Noticed} {
			for _, l := range section {
				for _, id := range l.FactIDs {
					raw := d.Snapshot.Proof[id]
					if len(raw) == 0 {
						t.Fatalf("orphan line %v", l)
					}
					for _, ref := range raw {
						used[ref] = true
					}
				}
			}
		}
		for _, item := range d.Facts {
			if used[item.ID] != item.Included {
				t.Fatalf("day %d: %s included=%v", day, item.ID, item.Included)
			}
			delete(used, item.ID)
		}
		if len(used) != 0 {
			t.Fatal("missing stored facts")
		}
		for _, change := range []func(*Content){func(c *Content) { c.Attention[0].Headline = "Alice replied" }, func(c *Content) { c.Handled[0].Line = "12 emails sent" }, func(c *Content) { c.Attention = c.Attention[1:] }, func(c *Content) { c.Handled[0].FactIDs = []string{"missing"} }, func(c *Content) { c.Noticed[0].Offer = "send" }} {
			var bad Content
			f.must(json.Unmarshal([]byte(text(d.Content)), &bad))
			change(&bad)
			if validate(d.Snapshot, bad) == nil {
				t.Fatal("accepted unsupported text", bad)
			}
		}
	}
	if calls != 100 || f.count(`SELECT count(*) FROM daily_briefings WHERE status='ready'`) != 100 {
		t.Fatal(calls)
	}
}

func TestManualBudgetPurgeAndRoutineConsent(t *testing.T) {
	f := setup(t)
	f.goal("r")
	f.model = func(_ context.Context, _, _, _ string, remaining float64) (string, float64, error) {
		return "", remaining, errors.New("provider unavailable")
	}
	f.clock = f.clock.Add(5 * time.Minute)
	f.sweep()
	f.clock = f.clock.Add(10 * time.Minute)
	base := f.today().Rows[0].ID
	for i := 0; i < manualLimit; i++ {
		f.goal(fmt.Sprint(i))
		_, e := f.BriefNow()
		f.must(e)
	}
	if _, e := f.BriefNow(); e == nil {
		t.Fatal("fourth manual accepted")
	}
	var cost float64
	f.must(f.core.DB.SQL().QueryRow(`SELECT sum(cost_usd) FROM daily_briefings`).Scan(&cost))
	if cost > dailyUSD+1e-9 || len(f.today().Rows) != 4 {
		t.Fatal(cost)
	}
	d, e := f.Get(base)
	f.must(e)
	if d.Content.Opening != firstOpening || len(d.Content.Attention) != 1 {
		t.Fatal("manual replaced the original")
	}
	f.must(f.core.DB.InsertScheduledTask(Storage.ScheduledTask{ID: "routine", AgentID: "default", Kind: "routine", Title: "Morning briefing", ScheduleJSON: `{}`}))
	if f.today().RoutineID != "routine" || f.count(`SELECT paused FROM scheduled_tasks WHERE id='routine'`) != 0 {
		t.Fatal("routine changed without approval")
	}
	f.must(f.ResolveRoutine("routine", false))
	if f.today().RoutineID != "" || f.count(`SELECT paused FROM scheduled_tasks WHERE id='routine'`) != 0 {
		t.Fatal("decline did not stick")
	}
	f.must(f.core.DB.PurgeAccountTables())
	if f.count(`SELECT count(*) FROM briefing_items`)+f.count(`SELECT count(*) FROM daily_briefings`)+f.count(`SELECT count(*) FROM app_settings WHERE key GLOB 'briefing.*'`) != 0 {
		t.Fatal("tenant data survived purge")
	}
}
