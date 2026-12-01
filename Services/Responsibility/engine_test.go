package Responsibility

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anyscapelabs/argus/Catalog"
	"github.com/anyscapelabs/argus/Provider"
	"github.com/anyscapelabs/argus/Services/Chat"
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
	s := New(&Shared.Core{DB: openTestDB(t), Overlay: &Provider.Overlay{}, Store: &Catalog.Store{}}, nil)
	f := &fixture{s, t, time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC)}
	s.now = func() time.Time { return f.clock }
	s.online = wake.NewOnlineWithProber(func() bool { return true })
	f.must(s.db().SetAppSetting(FeatureFlagSetting, "true"))
	s.core.OnEvent(s.onEvent)
	t.Cleanup(func() { s.ServiceShutdown() })
	return f
}
func (f *fixture) must(err error) {
	f.t.Helper()
	if err != nil {
		f.t.Fatal(err)
	}
}
func (f *fixture) count(query string, args ...any) int {
	f.t.Helper()
	var n int
	f.must(f.db().SQL().QueryRow(query, args...).Scan(&n))
	return n
}
func (f *fixture) newGoal(agent, name string) Storage.Responsibility {
	f.t.Helper()
	ms := f.clock.UnixMilli()
	deadline := f.clock.AddDate(0, 0, 30).UnixMilli()
	r := Storage.Responsibility{ID: id("r_"), AgentID: agent, Title: name, Goal: name, SuccessCriteria: []string{"Stored result exists"}, Status: Storage.RespActive, NextRunAt: &ms, DeadlineAt: &deadline, CreatedAt: ms, UpdatedAt: ms}
	f.must(Storage.InsertResponsibility(f.db().SQL(), r))
	return r
}
func (f *fixture) run(r Storage.Responsibility) Storage.Run {
	f.t.Helper()
	before := f.count(`SELECT count(*) FROM messages`)
	cl, err := f.claimDue(context.Background(), r.ID, id("u_"))
	f.must(err)
	if cl == nil {
		f.t.Fatal("unexpected skipped claim")
	}
	result := f.execute(context.Background(), *cl)
	if got := f.count(`SELECT count(*) FROM messages`); got != before {
		f.t.Fatalf("silent execution changed the transcript: %d rows before, %d before settlement", before, got)
	}
	f.must(result.finish())
	rows, err := f.Runs(r.ID, "")
	f.must(err)
	return rows[0]
}
func (f *fixture) row(id string) Storage.Responsibility {
	f.t.Helper()
	r, err := Storage.ReadResponsibility(f.db().SQL(), id)
	f.must(err)
	return r
}
func calls(c ...Chat.ToolCall) Chat.ModelResponse {
	return Chat.ModelResponse{Text: "MODEL PROSE MUST NOT LEAK", ToolCalls: c, CostUSD: .001}
}
func returns(r Chat.ModelResponse) Chat.ModelTurn {
	return func(context.Context, Chat.LoopConfig, []Chat.LoopMessage) (Chat.ModelResponse, error) { return r, nil }
}
func (f *fixture) connect() {
	f.t.Helper()
	q := f.db().SQL()
	f.must(Storage.CreateMCPConnection(q, Storage.MCPConnection{ID: "gmail_1", ServerID: "gmail", AccountEmail: "owner@example.com"}))
	f.must(Storage.UpsertAgentConnection(q, "default", "gmail_1", "full"))
}

var approvalCall = Chat.ToolCall{Name: "request_approval", Args: `{"action_kind":"email_send","payload":{"to":["john@example.com"],"subject":"Following up","body":"Here is the exact draft."}}`}

func (f *fixture) pending(r Storage.Responsibility) Storage.Approval {
	f.t.Helper()
	f.turn = returns(calls(approvalCall))
	if u := f.run(r); u.StopReason != "needs_approval" {
		f.t.Fatalf("pending: %+v", u)
	}
	d, err := f.Get(r.ID)
	f.must(err)
	if d.Approval == nil {
		f.t.Fatal("missing approval")
	}
	return *d.Approval
}

func (f *fixture) origin(agent string) string {
	f.t.Helper()
	seq, err := f.db().NextSeq(agent)
	f.must(err)
	key := id("chat_")
	f.must(f.db().InsertMessage(Storage.Message{ID: key, AgentID: agent, Seq: seq, Role: "assistant", Status: "streaming", BlocksJSON: "[]"}))
	return key
}

func (f *fixture) transcript() []Shared.ChatMessage {
	f.t.Helper()
	page := (&Chat.Service{Core: f.core}).GetChat("default", 0, 20)
	if page.Error != nil {
		f.t.Fatal(page.Error)
	}
	return page.Messages
}

func (f *fixture) notice(msg Shared.ChatMessage) card {
	f.t.Helper()
	if msg.Kind != Storage.MessageKindResponsibilityNotice || len(msg.Blocks) != 1 {
		f.t.Fatalf("not a chat notice: %+v", msg)
	}
	var c card
	f.must(json.Unmarshal([]byte(msg.Blocks[0].Text), &c))
	return c
}

func TestSilentEvidenceToReceipt(t *testing.T) {
	f := setup(t)
	f.connect()
	goal := "Find 20 construction companies in Masvingo and draft outreach"
	origin := f.origin("default")
	in := intent{Title: "Masvingo outreach", Goal: goal, Criteria: []string{"Save one draft for each of 20 companies"}, Target: 20, Unit: "companies", RequestQuote: goal}
	for i := 0; i < 2; i++ {
		_, err := InteractiveTool(f.Service, context.Background(), "default", origin, goal, "create_responsibility", jsonText(in))
		f.must(err)
	}
	f.must(f.db().FinalizeMessage(origin, nil, "I’ll work on the outreach drafts.", "complete", "", "", "", "", f.clock.UnixMilli()))
	if _, err := InteractiveTool(f.Service, context.Background(), "default", origin, goal, "create_responsibility", jsonText(in)); err == nil {
		t.Fatal("completed turn still allowed creation")
	}
	rs, err := f.List("default", "all")
	f.must(err)
	if len(rs) != 1 || rs[0].Status != Storage.RespActive {
		t.Fatalf("duplicate or not active: %+v", rs)
	}
	r := rs[0]
	if msgs := f.transcript(); len(msgs) != 1 || msgs[0].ID != origin || msgs[0].ID != r.OriginMessageID {
		t.Fatalf("creation chip has no matching reply: %+v", msgs)
	}
	var refs []string
	for batch := 0; batch < 2; batch++ {
		f.turn = func(ctx context.Context, c Chat.LoopConfig, m []Chat.LoopMessage) (Chat.ModelResponse, error) {
			if !Shared.IsUnattended(ctx) || len(c.Opening) > ContextPackMaxTokens {
				t.Fatal("unbounded or interactive context")
			}
			if len(m) == 1 {
				var tools []Chat.ToolCall
				for i := 0; i < 10; i++ {
					name := fmt.Sprintf("Company %d", batch*10+i)
					tools = append(tools, Chat.ToolCall{Name: "save_artifact", Args: jsonText(map[string]string{"title": name, "body": "# " + name + "\n\nDraft outreach."})})
				}
				return calls(tools...), nil
			}
			for _, v := range m {
				if v.Role == "tool" {
					refs = append(refs, v.Content)
				}
			}
			return calls(Chat.ToolCall{Name: "report_run", Args: jsonText(report{Status: "progress", Summary: "Drafts saved.", Progress: &Storage.Progress{Done: len(refs), Target: 20, Unit: "companies"}, Evidence: refs})}), nil
		}
		u := f.run(r)
		if u.StopReason != "progress" || u.ToolCalls != 11 {
			t.Fatalf("batch: %+v", u)
		}
		f.clock = f.clock.Add(15 * time.Minute)
	}
	if f.count(`SELECT count(*) FROM messages`) != 1 || f.row(r.ID).Progress.Done != 20 {
		t.Fatal("silent evidence was not confined to panel")
	}
	a := f.pending(r)
	var dispatched atomic.Int32
	f.sendEmail = func(_ context.Context, act Storage.Action, p Chat.ApprovalEmail) error {
		dispatched.Add(1)
		approved, err := Storage.ReadApproval(f.db().SQL(), a.ID)
		if err != nil || approved.Status != "approved" || approved.ActionID != act.ID || approved.PayloadHash != fingerprint("email_send", jsonText(p)) {
			t.Fatal("dispatch without hash-matched approval")
		}
		return Storage.RecordActionReceipt(f.db().SQL(), Storage.ActionReceipt{ActionID: act.ID, MessageID: "receipt-123"})
	}
	f.must(f.Approve(a.ID))
	if err = f.Approve(a.ID); err == nil || dispatched.Load() != 1 {
		t.Fatal("approval reused")
	}
	f.must(f.recover())
	f.clock = f.clock.Add(15 * time.Minute)
	f.turn = returns(calls(Chat.ToolCall{Name: "report_run", Args: jsonText(report{Status: "completed", Summary: "All 20 drafts saved.", Progress: &Storage.Progress{Done: 20, Target: 20, Unit: "companies"}, Evidence: refs})}))
	u := f.run(r)
	if u.StopReason != "completed" {
		t.Fatalf("completion: %+v", u)
	}
	view, err := f.Approval(a.ID)
	f.must(err)
	msgs := f.transcript()
	if len(msgs) != 3 || msgs[0].ID != origin || !strings.Contains(msgs[2].Text, "receipt-123") || strings.Contains(msgs[1].Text, "MODEL PROSE") {
		t.Fatalf("chat: %+v", msgs)
	}
	request, outcome := f.notice(msgs[1]), f.notice(msgs[2])
	if request.Kind != "blocked" || request.ApprovalID != a.ID || outcome.Kind != "approved" || outcome.ApprovalID != request.ApprovalID || outcome.ResponsibilityID != r.ID || outcome.Receipt != "receipt-123" || view.Status != "sent" || view.Receipt != outcome.Receipt {
		t.Fatalf("approval and chat disagree: %+v, %+v, %+v", view, request, outcome)
	}
	if f.count(`SELECT count(*) FROM messages WHERE kind<>'responsibility_notice' AND id<>?`, origin) != 0 {
		t.Fatal("worker wrote transcript rows")
	}
}

func TestApprovalStops(t *testing.T) {
	for _, op := range []string{"tamper", "deny", "pause", "cancel", "expiry", "ambiguous", "failed"} {
		t.Run(op, func(t *testing.T) {
			f := setup(t)
			f.connect()
			r := f.newGoal("default", "Follow up with John")
			a := f.pending(r)
			want := Storage.ApprovalRevoked
			notices := 1
			dispatches := 0
			f.sendEmail = func(_ context.Context, act Storage.Action, _ Chat.ApprovalEmail) error {
				dispatches++
				switch op {
				case "failed":
					f.must(Storage.SetActionStatus(f.db().SQL(), act.ID, "failed"))
					return errors.New("Gmail refused the send")
				case "ambiguous":
					return errors.New("provider disconnected")
				default:
					t.Fatal("unexpected dispatch")
					return nil
				}
			}
			switch op {
			case "tamper":
				_, err := f.db().SQL().Exec(`UPDATE responsibility_approvals SET payload_json='{}' WHERE id=?`, a.ID)
				f.must(err)
				if f.Approve(a.ID) == nil {
					t.Fatal("changed payload approved")
				}
				notices++
			case "deny":
				f.must(f.Deny(a.ID))
				want = "denied"
			case "pause":
				f.must(f.Pause(r.ID))
			case "cancel":
				f.must(f.Cancel(r.ID, "by you"))
				notices++
			case "expiry":
				f.clock = f.clock.AddDate(0, 0, 8)
				f.must(f.maintenance(f.clock))
				want = "expired"
				notices++
			case "ambiguous", "failed":
				f.must(f.Approve(a.ID))
				want = "approved"
				notices++
			}
			got, err := Storage.ReadApproval(f.db().SQL(), a.ID)
			f.must(err)
			if got.Status != want {
				t.Fatalf("status %s", got.Status)
			}
			f.must(f.recover())
			if f.Approve(a.ID) == nil {
				t.Fatal("settled approval accepted")
			}
			if n := f.count(`SELECT count(*) FROM messages`); n != notices {
				t.Fatalf("notices %d != %d", n, notices)
			}
			if f.count(`SELECT count(*) FROM messages WHERE text LIKE '%sent one email%'`) != 0 {
				t.Fatal("sent claim without receipt")
			}
			view, err := f.Approval(a.ID)
			f.must(err)
			if want == "approved" {
				status, text, reason := "unknown", "could not be confirmed", "send_unconfirmed"
				if op == "failed" {
					status, text, reason = "failed", "failed to send", "send_failed"
				}
				msgs := f.transcript()
				if len(msgs) != 2 || !strings.Contains(msgs[1].Text, text) || f.notice(msgs[1]).ApprovalID != a.ID || f.row(r.ID).StatusReason != reason || dispatches != 1 {
					t.Fatalf("unexpected settlement after recovery: %+v, %d dispatches", msgs, dispatches)
				}
				want = status
			}
			if view.Status != want || view.Receipt != "" {
				t.Fatalf("approval card: got %+v, want %s without a receipt", view, want)
			}
		})
	}
}

func TestClaimCrashBusyOfflineAndCancellation(t *testing.T) {
	f := setup(t)
	f.chat = &Chat.Service{Core: f.core}
	r := f.newGoal("default", "A scheduled follow-up")
	f.online = wake.NewOnlineWithProber(func() bool { return false })
	_, err := f.sweep()
	f.must(err)
	release, ok := Chat.ReserveSilent(f.chat, "default", "interactive")
	if !ok {
		t.Fatal("reservation")
	}
	f.online = wake.NewOnlineWithProber(func() bool { return true })
	_, err = f.sweep()
	f.must(err)
	release()
	if got := f.row(r.ID); got.RunsToday != 0 || got.Version != r.Version || *got.NextRunAt != *r.NextRunAt {
		t.Fatal("skip consumed due time")
	}
	cl, err := f.claimDue(context.Background(), r.ID, "claimed")
	f.must(err)
	if cl == nil {
		t.Fatal("not claimed")
	}
	f.must(f.recover())
	if _, err = f.claimDue(context.Background(), r.ID, "duplicate"); !errors.Is(err, errSkip) {
		t.Fatal("reclaimed crashed occurrence")
	}
	if f.count(`SELECT count(*) FROM responsibility_runs WHERE stop_reason='abandoned'`) != 1 {
		t.Fatal("open run not closed")
	}
	f.clock = f.clock.Add(16 * time.Minute)
	started := make(chan struct{})
	stopped := make(chan struct{})
	f.turn = func(ctx context.Context, _ Chat.LoopConfig, _ []Chat.LoopMessage) (Chat.ModelResponse, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return Chat.ModelResponse{}, ctx.Err()
	}
	f.must(f.start(r.ID))
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("not started")
	}
	f.must(f.Cancel(r.ID, "by you"))
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel did not interrupt provider")
	}
	f.wg.Wait()
	if f.row(r.ID).Status != "cancelled" || f.count(`SELECT count(*) FROM messages`) != 1 {
		t.Fatal("late worker overwrote cancel")
	}
}

func TestBudgetStopsAndSilence(t *testing.T) {
	cases := []struct {
		name, reason string
		turn         Chat.ModelTurn
	}{{"free text", "no_report", returns(calls())}, {"invalid evidence", "invalid_claim", returns(calls(Chat.ToolCall{Name: "report_run", Args: `{"status":"completed","summary":"done","progress":{"done":1,"target":1},"evidence":["artifact:other-goal"]}`}))}, {"parallel calls", "stopped_call_budget", returns(calls(make([]Chat.ToolCall, 40)...))}, {"cost", "stopped_budget", returns(Chat.ModelResponse{CostUSD: .1})}, {"no progress", "stopped_no_progress", returns(calls(Chat.ToolCall{Name: "execute_command"}))}, {"rounds", "stopped_round_budget", func(_ context.Context, _ Chat.LoopConfig, m []Chat.LoopMessage) (Chat.ModelResponse, error) {
		name := "list_responsibilities"
		if len(m)%4 == 1 {
			return calls(Chat.ToolCall{Name: name}, Chat.ToolCall{Name: name}), nil
		}
		return calls(Chat.ToolCall{Name: name}), nil
	}}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			r := f.newGoal("default", "Find qualified prospects")
			f.turn = tc.turn
			u := f.run(r)
			if u.StopReason != tc.reason || u.ToolCalls > 15 || u.Rounds > 8 || u.CostUSD > .10 {
				t.Fatalf("unexpected run: %+v", u)
			}
			if f.count(`SELECT count(*) FROM messages`) != 0 {
				t.Fatal("leaked run into chat")
			}
			if tc.reason == "no_report" {
				for i := 0; i < 2; i++ {
					f.clock = f.clock.Add(15 * time.Minute)
					f.run(r)
				}
				if f.row(r.ID).StatusReason != "stuck" || f.count(`SELECT count(*) FROM messages WHERE kind='responsibility_notice'`) != 1 {
					t.Fatal("missing single three-failure stop")
				}
			}
		})
	}
}

func TestPurgeAndRetention(t *testing.T) {
	f := setup(t)
	r := f.newGoal("default", "Persistent follow-up")
	q := f.db().SQL()
	f.must(Storage.AddTrigger(q, Storage.Trigger{ID: "tr", ResponsibilityID: r.ID, Type: "event", Event: "mcp.connected", Active: true}))
	f.connect()
	f.pending(r)
	for i := 0; i < 25; i++ {
		_, err := q.Exec(`INSERT INTO responsibility_runs(id,responsibility_id,started_at,ended_at) VALUES(?,?,?,?)`, fmt.Sprint(i), r.ID, i, i)
		f.must(err)
		_, err = Storage.RespEvent(q, r.ID, "", "test", fmt.Sprint(i), "{}", int64(i))
		f.must(err)
	}
	f.must(Storage.PruneResponsibilityHistory(q, 100, 20))
	if f.count(`SELECT count(*) FROM responsibility_runs`) != 20 || f.count(`SELECT count(*) FROM responsibility_events`) != 20 {
		t.Fatal("retention lost history floor")
	}
	f.must(f.db().PurgeAccountTables())
	for _, table := range []string{"responsibilities", "responsibility_triggers", "responsibility_runs", "responsibility_events", "responsibility_approvals"} {
		if f.count(`SELECT count(*) FROM `+table) != 0 {
			t.Errorf("%s not purged", table)
		}
	}
}

func TestNoticeAndStateRollbackTogether(t *testing.T) {
	f := setup(t)
	r := f.newGoal("default", "Complete the follow-up")
	q := f.db().SQL()
	_, err := q.Exec(`CREATE TRIGGER refuse_notice BEFORE INSERT ON messages BEGIN SELECT RAISE(ABORT,'disk error'); END`)
	f.must(err)
	if f.Cancel(r.ID, "by you") == nil {
		t.Fatal("transition survived a failed notice")
	}
	if f.row(r.ID).Status != "active" || f.count(`SELECT count(*) FROM responsibility_events`) != 0 {
		t.Fatal("partial commit")
	}
	_, err = q.Exec(`DROP TRIGGER refuse_notice`)
	f.must(err)
	f.must(f.Cancel(r.ID, "by you"))
	var c change
	f.must(f.db().WithTx(func(tx *sql.Tx) error {
		c = change{tx: tx, r: f.rowForTx(tx, r.ID), notice: "cancelled", now: f.clock.UnixMilli()}
		d, e := writeNotice(&c)
		if d != nil {
			t.Fatal("dedupe failed")
		}
		return e
	}))
	if f.count(`SELECT count(*) FROM messages`) != 1 {
		t.Fatal("notice duplicated")
	}
}
func (f *fixture) rowForTx(tx *sql.Tx, id string) Storage.Responsibility {
	r, err := Storage.ReadResponsibility(tx, id)
	f.must(err)
	return r
}
