package Responsibility

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/anyscapelabs/argus/Services/Chat"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (rt roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func TestFollowupWaitsForJohnOrThreeDays(t *testing.T) {
	f := setup(t)
	f.connect()
	ctx := context.Background()
	at := f.clock.AddDate(0, 0, 3).UnixMilli()
	origin := f.origin("default")
	for _, name := range []string{"John", "Mary"} {
		text := "Follow up with " + name + " in 3 days"
		in := intent{Title: "Follow up with " + name, Goal: text, Criteria: []string{"Check for the requested reply"}, RequestQuote: text, Triggers: []triggerInput{{Type: "schedule", At: at}, {Type: "event", Event: Shared.EventGmailEmailReceived, Filter: map[string]string{"from": strings.ToLower(name) + "@example.com"}}}}
		_, err := InteractiveTool(f.Service, ctx, "default", origin, text, "create_responsibility", jsonText(in))
		f.must(err)
	}
	var httpCalls, modelCalls int
	f.turn = func(context.Context, Chat.LoopConfig, []Chat.LoopMessage) (Chat.ModelResponse, error) {
		modelCalls++
		return calls(Chat.ToolCall{Name: "report_run", Args: `{"status":"waiting","summary":"Waiting for another reply"}`}), nil
	}
	f.mailClient = func(context.Context, string) (*http.Client, error) {
		return &http.Client{Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
			httpCalls++
			var body string
			switch req.URL.Path {
			case "/gmail/v1/users/me/profile":
				body = `{"historyId":"15"}`
			case "/gmail/v1/users/me/history":
				if req.URL.Query().Get("startHistoryId") == "" {
					t.Fatal("cursor missing")
				}
				body = `{"historyId":"16","history":[{"messagesAdded":[{"message":{"id":"one","threadId":"th"}},{"message":{"id":"one","threadId":"th"}}]}]}`
			case "/gmail/v1/users/me/messages/one":
				if req.URL.Query().Get("format") != "metadata" {
					t.Fatal("watcher fetched body")
				}
				body = `{"payload":{"headers":[{"name":"From","value":"John <john@example.com>"}]}}`
			default:
				t.Fatalf("unexpected Gmail route %s", req.URL.Path)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		})}, nil
	}
	_, err := f.sweep()
	f.must(err)
	f.wg.Wait()
	if modelCalls != 0 || httpCalls != 1 {
		t.Fatalf("while waiting: %d model, %d HTTP", modelCalls, httpCalls)
	}
	f.clock = f.clock.Add(4 * time.Minute)
	_, err = f.sweep()
	f.must(err)
	if httpCalls != 1 {
		t.Fatal("polled before five minutes")
	}
	f.clock = f.clock.Add(time.Minute)
	_, err = f.sweep()
	f.must(err)
	f.wg.Wait()
	if modelCalls != 1 || f.count(`SELECT count(*) FROM responsibility_events WHERE type='wake'`) != 1 {
		t.Fatal("duplicate or missing email wake")
	}
	rs, err := f.List("default", "open")
	f.must(err)
	for _, r := range rs {
		if strings.Contains(r.Title, "John") {
			if r.Status != Storage.RespWaiting {
				t.Fatal("John not waiting")
			}
			f.must(f.Pause(r.ID))
		} else if r.RunsToday != 0 || *r.NextRunAt != at {
			t.Fatal("wrong filter consumed Mary's due time")
		}
	}
	f.clock = time.UnixMilli(at)
	_, err = f.sweep()
	f.must(err)
	f.wg.Wait()
	if modelCalls != 2 {
		t.Fatal("scheduled fallback did not fire exactly once")
	}
	for _, r := range rs {
		if f.row(r.ID).Status != "paused" {
			f.must(f.Pause(r.ID))
		}
	}
	before := httpCalls
	polled, err := f.pollGmail(ctx)
	f.must(err)
	if polled || httpCalls != before {
		t.Fatal("watcher remained active")
	}
	if f.count(`SELECT count(*) FROM messages WHERE kind='responsibility_notice'`) != 0 {
		t.Fatal("waiting or progress leaked to chat")
	}
}
func TestEventDedupeDebounceAndAgentBoundary(t *testing.T) {
	f := setup(t)
	r := f.newGoal("default", "Wait for a connection")
	f.must(Storage.AddTrigger(f.db().SQL(), Storage.Trigger{ID: "m", ResponsibilityID: r.ID, Type: "event", Event: Shared.EventMCPConnected, FilterJSON: `{"server_id":"gmail"}`, Active: true}))
	f.must(f.change(r.ID, func(c *change) error { c.r.NextRunAt = nil; return c.move(Storage.RespWaiting, "") }))
	emit := func(agent, id string) {
		f.core.EmitEvent(Shared.EventMCPConnected, map[string]string{"id": id, "server_id": "gmail", "agent_id": agent})
	}
	emit("other-agent", "off")
	if f.row(r.ID).Status != "waiting" {
		t.Fatal("wrong agent woke")
	}
	for i := 0; i < 10; i++ {
		emit("default", fmt.Sprint(i))
	}
	if f.count(`SELECT count(*) FROM responsibility_events WHERE type='wake'`) != 1 || f.row(r.ID).Status != "active" {
		t.Fatal("burst was not coalesced")
	}
	f.clock = f.clock.Add(time.Hour)
	emit("default", "0")
	if f.count(`SELECT count(*) FROM responsibility_events WHERE type='event'`) != 10 {
		t.Fatal("replayed external ID was not deduplicated")
	}
	if validateFilter(Shared.EventGmailEmailReceived, nil) == nil {
		t.Fatal("accepted any-email trigger")
	}
}

func TestTenantFenceCancelsBeforePurge(t *testing.T) {
	f := setup(t)
	r := f.newGoal("default", "Work in the old account")
	started := make(chan struct{})
	f.turn = func(ctx context.Context, _ Chat.LoopConfig, _ []Chat.LoopMessage) (Chat.ModelResponse, error) {
		close(started)
		<-ctx.Done()
		return calls(approvalCall), nil
	}
	f.must(f.start(r.ID))
	<-started
	release := FenceTenant(f.Service)
	f.must(f.db().PurgeAccountTables())
	release()
	f.wg.Wait()
	if n := f.count(`SELECT count(*) FROM messages`) + f.count(`SELECT count(*) FROM responsibility_runs`) + f.count(`SELECT count(*) FROM responsibility_approvals`); n != 0 {
		t.Fatal("old worker wrote into new tenant")
	}
}

func TestDailyAdmissionAndAccountReservation(t *testing.T) {
	f := setup(t)
	q := f.db().SQL()
	r := f.newGoal("default", "A goal with a daily cap")
	day := f.clock.Format(time.DateOnly)
	_, err := q.Exec(`UPDATE responsibilities SET runs_today=20,runs_day=? WHERE id=?`, day, r.ID)
	f.must(err)
	f.turn = returns(calls())
	_, err = f.sweep()
	f.must(err)
	f.wg.Wait()
	if *f.row(r.ID).NextRunAt != *r.NextRunAt || f.count(`SELECT count(*) FROM messages`) != 0 {
		t.Fatal("daily skip consumed due time or spoke")
	}
	f.clock = f.clock.AddDate(0, 0, 1)
	cl, err := f.claimDue(context.Background(), r.ID, "new-day")
	f.must(err)
	if cl == nil || cl.r.RunsToday != 1 {
		t.Fatal("did not reset daily counter")
	}
	f.must(f.execute(context.Background(), *cl).finish())
	day = f.clock.Format(time.DateOnly)
	for i := 0; i < 5; i++ {
		a := f.newGoal("default", fmt.Sprintf("Already spent %d", i))
		_, err = q.Exec(`UPDATE responsibilities SET spend_today_usd=?,runs_day=? WHERE id=?`, .99, day, a.ID)
		f.must(err)
	}
	a := f.newGoal("default", "Next eligible goal")
	f.must(f.db().SaveAgentProfile(Storage.AgentProfile{ID: "other", AgentName: "Other"}))
	b := f.newGoal("other", "Another eligible goal")
	cl, err = f.claimDue(context.Background(), a.ID, "last-cents")
	f.must(err)
	if cl == nil || cl.reserved <= 0 || cl.reserved > .05 {
		t.Fatalf("reservation %+v", cl)
	}
	if _, err = f.claimDue(context.Background(), b.ID, "oversubscribe"); !errors.Is(err, errSkip) {
		t.Fatalf("oversubscribed: %v", err)
	}
	f.turn = returns(Chat.ModelResponse{CostUSD: cl.reserved})
	f.must(f.execute(context.Background(), *cl).finish())
	cl, err = f.claimDue(context.Background(), b.ID, "account-limit")
	f.must(err)
	if cl != nil || f.row(b.ID).StatusReason != "account_budget" {
		t.Fatal("account exhaustion did not block")
	}
}
