package Responsibility

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/anyscapelabs/argus/Services/Artifacts"
	"github.com/anyscapelabs/argus/Services/Chat"
	"github.com/anyscapelabs/argus/Services/Scheduler/wake"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"math"
	"slices"
	"strings"
	"time"
)

type execution struct {
	s         *Service
	cl        claim
	stats     Storage.Run
	proposal  *report
	approval  *Storage.Approval
	blocked   string
	permitted map[string]bool
}

func (s *Service) execute(ctx context.Context, cl claim) *execution {
	e := execution{s: s, cl: cl, stats: cl.run, permitted: map[string]bool{}}
	ctx = Shared.WithAccessTierCap(Shared.WithUnattended(ctx), "draft")
	ctx = Shared.WithDeferralSink(ctx, func(tool string) { e.blocked = "permission" })
	tools := Chat.ResponsibilityRunTools()
	opening, err := s.contextPack(cl)
	if err == nil && len(cl.r.ToolScope) > 0 && s.chat != nil && s.chat.MCP != nil && s.chat.MCP.Manager() != nil {
		var defs []Chat.ToolSpec
		defs, err = Chat.BuildAgentMCPTools(ctx, s.db().SQL(), s.chat.MCP.Manager(), cl.r.AgentID)
		for _, d := range defs {
			if slices.Contains(cl.r.ToolScope, d.Name) {
				tools = append(tools, d)
			}
		}
	}
	for _, t := range tools {
		e.permitted[t.Name] = true
	}
	cfg := Chat.LoopConfig{AgentID: cl.r.AgentID, ThreadID: cl.run.ID, System: runPrompt, Opening: opening, Tools: tools, MaxRounds: MaxRoundsPerRun, MaxToolCalls: MaxToolCallsPerRun, Deadline: RunTimeoutSeconds * time.Second,
		RemainingUSD: func() float64 { return cl.reserved - e.stats.CostUSD }, Spend: func(in, out int, cost float64) error {
			e.stats.InputTokens += in
			e.stats.OutputTokens += out
			if cost < 0 || math.IsNaN(cost) || math.IsInf(cost, 0) {
				e.stats.CostUSD = cl.reserved
				return Chat.ErrTurnBudget
			}
			e.stats.CostUSD += cost
			if e.stats.CostUSD >= cl.reserved-1e-12 {
				return Chat.ErrTurnBudget
			}
			return nil
		}, OnStop: func(reason string) { e.stats.StopReason = reason }, Done: func() bool { return e.proposal != nil || e.approval != nil || e.blocked != "" }, Exec: e.exec,
		Turn: func(ctx context.Context, cfg Chat.LoopConfig, m []Chat.LoopMessage) (Chat.ModelResponse, error) {
			e.stats.Rounds++
			if s.turn == nil {
				return Chat.ModelResponse{}, errors.New("no model")
			}
			return s.turn(ctx, cfg, m)
		}}
	// nil DB is deliberate: do not drain a chat/delegation inbox or persist a
	// transcript. The responsibility run row owns all accounting.
	if err == nil {
		_, err = Chat.RunAgentLoop(ctx, nil, cfg)
	}
	if err != nil {
		e.stats.StopReason = "model_error"
		if errors.Is(err, Chat.ErrUnpricedModel) {
			e.blocked = "model_price"
		}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		e.stats.StopReason = "deadline"
	} else if ctx.Err() != nil {
		e.stats.StopReason = "cancelled"
	}
	return &e
}
func (e *execution) exec(ctx context.Context, _ Chat.LoopConfig, call Chat.ToolCall) (string, error) {
	e.stats.ToolCalls++
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if !e.permitted[call.Name] || len(call.Args) > 65536 {
		return "", errors.New("tool unavailable in this responsibility")
	}
	q := e.s.db().SQL()
	r := e.cl.r
	switch call.Name {
	case "report_run":
		var p report
		if len(call.Args) > 16000 || json.Unmarshal([]byte(call.Args), &p) != nil {
			return "", errors.New("invalid structured report")
		}
		e.proposal = &p
		return "reported", nil
	case "request_approval":
		a, err := prepareApproval(q, r, e.cl.run.ID, call.Args, e.s.now())
		if errors.Is(err, errReconnect) {
			e.blocked = "reconnect"
		}
		if err != nil {
			return "", err
		}
		e.approval = &a
		return "pending approval", nil
	case "save_artifact":
		var in struct{ Title, Body string }
		if json.Unmarshal([]byte(call.Args), &in) != nil || !validText(in.Title, 1, 160) {
			return "", errors.New("title and Markdown body required")
		}
		res := Artifacts.SaveEvidence(e.s.db(), r.AgentID, r.ID, in.Title, in.Body)
		if res.Error != nil {
			return "", res.Error
		}
		if res.Rejected {
			return "", errors.New(res.Findings)
		}
		return "artifact:" + res.Artifact.ID, nil
	case "web_search":
		var in struct {
			Query string
			Max   int `json:"max_results"`
		}
		if json.Unmarshal([]byte(call.Args), &in) != nil || !validText(in.Query, 1, 500) || e.s.chat == nil {
			return "", errors.New("search query required")
		}
		a := Chat.WebSearch(ctx, e.s.chat, in.Query, in.Max)
		if a.Err != "" {
			return "", errors.New(a.Err)
		}
		return jsonText(map[string]string{"quoted_search_data": clip(a.Render(), 6000)}), nil
	case "list_responsibilities":
		rows, err := Storage.RespList(q, r.AgentID, "open")
		return clip(jsonText(rows), 4000), err
	default:
		if !slices.Contains(r.ToolScope, call.Name) || !strings.Contains(call.Name, "__") || e.s.chat == nil || e.s.chat.MCP == nil {
			return "", errors.New("outside tool scope")
		}
		text, err := Chat.ExecuteGuardedTool(ctx, q, e.s.chat.MCP.Manager(), r.AgentID, e.cl.run.ID, 0, call.Name, call.Args, nil)
		if err != nil {
			if Chat.NeedsReconnect(err) {
				e.blocked = "reconnect"
			}
			return "", err
		}
		return jsonText(map[string]string{"quoted_connector_data": clip(text, 6000)}), nil
	}
}
func (e *execution) finish() error {
	return e.s.change(e.cl.r.ID, func(c *change) error {
		u := &e.stats
		c.run = u.ID
		if c.r.RunsDay == e.cl.r.RunsDay {
			c.r.SpendTodayUSD = max(0, c.r.SpendTodayUSD-e.cl.reserved+u.CostUSD)
		}
		next := c.now + millis(MinGapMinutes*time.Minute)
		p := e.proposal
		switch {
		case c.from != Storage.RespActive || c.r.Version != e.cl.r.Version:
			u.StopReason = "superseded"
		case c.r.DeadlineAt != nil && *c.r.DeadlineAt <= c.now:
			u.StopReason = "deadline"
			if err := c.move(Storage.RespCancelled, "deadline"); err != nil {
				return err
			}
		case u.StopReason == "cancelled":
			c.r.NextRunAt = &next
		case e.blocked != "":
			u.StopReason = "blocked"
			if err := c.move(Storage.RespBlocked, e.blocked); err != nil {
				return err
			}
		case e.approval != nil && u.StopReason == "completed":
			if err := saveApproval(c, *e.approval); err != nil {
				return err
			}
			u.StopReason = "needs_approval"
			u.ResultJSON = jsonText(map[string]string{"status": "needs_approval", "summary": "Email awaiting approval"})
			c.r.ConsecutiveFailures = 0
		case p != nil && u.StopReason == "completed":
			if err := validateReport(c.tx, c.r, *p); err != nil {
				u.StopReason = "invalid_claim"
				u.Error = err.Error()
				if err = c.event("invalid_claim", "claim:"+u.ID, map[string]string{"reason": u.Error}); err != nil {
					return err
				}
				if err := retryOrBlock(c, next); err != nil {
					return err
				}
			} else {
				if err := e.apply(c, *p, next); err != nil {
					return err
				}
				c.r.ConsecutiveFailures = 0
				u.StopReason = p.Status
				u.ResultJSON = jsonText(p)
			}
		default:
			if u.StopReason == "completed" || u.StopReason == "" {
				u.StopReason = "no_report"
			}
			if err := retryOrBlock(c, next); err != nil {
				return err
			}
		}
		res, err := c.tx.Exec(`UPDATE responsibility_runs SET ended_at=?,stop_reason=?,result_json=?,tool_calls=?,rounds=?,input_tokens=?,output_tokens=?,cost_usd=?,error=? WHERE id=? AND ended_at IS NULL`, c.now, u.StopReason, u.ResultJSON, u.ToolCalls, u.Rounds, u.InputTokens, u.OutputTokens, u.CostUSD, u.Error, u.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return Storage.ErrStale
		}
		return c.event("run_finished", "run:"+u.ID, map[string]string{"stop_reason": u.StopReason})
	})
}

func retryOrBlock(c *change, next int64) error {
	c.r.ConsecutiveFailures++
	if c.r.ConsecutiveFailures >= MaxConsecutiveFailures {
		return c.move(Storage.RespBlocked, "stuck")
	}
	next = max(next, c.now+millis(wake.Backoff(c.r.ConsecutiveFailures)))
	c.r.NextRunAt = &next
	return nil
}
func (e *execution) apply(c *change, p report, next int64) error {
	if p.Progress != nil {
		if p.Progress.Done < c.r.Progress.Done {
			if err := c.event("progress_decreased", "decrease:"+c.run, p.Progress); err != nil {
				return err
			}
		}
		c.r.Progress = *p.Progress
	}
	c.r.NextAction = p.NextAction
	if p.Minutes > 0 {
		next = c.now + int64(max(MinGapMinutes, min(p.Minutes, MaxDeadlineDays*1440)))*60000
	}
	c.r.NextRunAt = &next
	switch p.Status {
	case "completed":
		return c.move(Storage.RespCompleted, "")
	case "blocked":
		reason := "needs_input"
		if p.BlockedReason == "reconnect" {
			reason = "reconnect"
		}
		return c.move(Storage.RespBlocked, reason)
	case "waiting":
		if err := c.move(Storage.RespWaiting, ""); err != nil {
			return err
		}
		if p.Wait != nil {
			t, err := trigger(triggerInput{Type: Storage.TriggerEvent, Event: p.Wait.Event, Filter: p.Wait.Filter}, c.r.ID, c.now)
			if err != nil {
				return err
			}
			var exists bool
			if err = c.tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM responsibility_triggers WHERE responsibility_id=? AND active AND event=? AND filter_json=?)`, c.r.ID, t.Event, t.FilterJSON).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				if err = Storage.AddTrigger(c.tx, t); err != nil {
					return err
				}
			}
		}
		if p.Minutes <= 0 {
			c.r.NextRunAt = nil
		}
	}
	var scheduled *int64
	if err := c.tx.QueryRow(`SELECT min(at) FROM responsibility_triggers WHERE responsibility_id=? AND type='schedule' AND active`, c.r.ID).Scan(&scheduled); err != nil {
		return err
	}
	if scheduled != nil && (c.r.NextRunAt == nil || *scheduled < *c.r.NextRunAt) {
		n := max(*scheduled, c.now+int64(MinGapMinutes)*60000)
		c.r.NextRunAt = &n
	}
	if p.Status == "waiting" && c.r.NextRunAt == nil {
		var count int
		if err := c.tx.QueryRow(`SELECT count(*) FROM responsibility_triggers WHERE responsibility_id=? AND active`, c.r.ID).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			c.r.NextRunAt = &next
		}
	}
	return nil
}
