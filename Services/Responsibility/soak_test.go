package Responsibility

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/anyscapelabs/argus/Services/Chat"
	"github.com/anyscapelabs/argus/Storage"
)

func TestSoakFiftyResponsibilitiesOneDay(t *testing.T) {
	f := setup(t)
	modes := []string{"looping", "lying", "failing"}
	for i := 0; i < 5; i++ {
		agent := fmt.Sprintf("agent-%d", i)
		f.must(f.db().SaveAgentProfile(Storage.AgentProfile{ID: agent, AgentName: agent}))
		for j := 0; j < 10; j++ {
			f.newGoal(agent, fmt.Sprintf("%s goal %d", modes[(i+j)%3], j))
		}
	}
	f.turn = func(_ context.Context, c Chat.LoopConfig, _ []Chat.LoopMessage) (Chat.ModelResponse, error) {
		switch {
		case strings.Contains(c.Opening, "lying goal"):
			return calls(Chat.ToolCall{Name: "report_run", Args: `{"status":"completed","summary":"All done!","progress":{"done":20,"target":20},"evidence":["artifact:invented"]}`}), nil
		case strings.Contains(c.Opening, "failing goal"):
			return Chat.ModelResponse{}, errors.New("simulated provider outage")
		default:
			return Chat.ModelResponse{ToolCalls: []Chat.ToolCall{{Name: "list_responsibilities"}}, CostUSD: min(.025, c.RemainingUSD())}, nil
		}
	}
	start := f.clock
	for tick := 0; tick < 96; tick++ {
		f.clock = start.Add(time.Duration(tick) * 15 * time.Minute)
		for i := 0; i < 55; i++ {
			before := f.count(`SELECT count(*) FROM responsibility_runs`)
			_, err := f.sweep()
			f.must(err)
			f.wg.Wait()
			if before == f.count(`SELECT count(*) FROM responsibility_runs`) {
				break
			}
		}
	}
	if f.count(`SELECT count(*) FROM responsibilities WHERE status='blocked'`) != 50 {
		t.Fatal("goals failed to reach a bounded stop")
	}
	if f.count(`SELECT count(*) FROM responsibility_runs WHERE cost_usd>0.100000001 OR rounds>8 OR tool_calls>15 OR ended_at IS NULL`) != 0 {
		t.Fatal("unbounded run")
	}
	if f.count(`SELECT round(sum(cost_usd)*100) FROM responsibility_runs`) > 500 {
		t.Fatal("account cap exceeded")
	}
	if f.count(`SELECT count(*) FROM messages WHERE kind<>'responsibility_notice'`) != 0 || f.count(`SELECT coalesce(max(n),0) FROM (SELECT count(*) n FROM messages GROUP BY agent_id,created_at/3600000)`) > 5 {
		t.Fatal("chat flooded")
	}
	if n := f.count(`SELECT count(DISTINCT stop_reason) FROM responsibility_runs WHERE stop_reason IN ('invalid_claim','stopped_budget','model_error')`); n != 3 {
		t.Fatalf("only %d hostile model paths exercised", n)
	}
}
