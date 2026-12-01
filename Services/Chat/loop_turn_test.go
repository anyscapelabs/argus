package Chat

import (
	"context"
	"errors"
	"github.com/anyscapelabs/argus/Models"
	"github.com/anyscapelabs/argus/Protocol"
	"strings"
	"testing"
	"time"
)

func TestSilentTurnPreflightAndDeadline(t *testing.T) {
	rate := 10.
	price := &Models.Cost{Input: &rate, Output: &rate}
	req := Protocol.Request{System: strings.Repeat("a", 900), MaxOutputTokens: 16000}
	bound, err := boundRequest(&req, price, .1)
	if err != nil || bound > .1 || req.MaxOutputTokens >= 16000 || req.MaxOutputTokens <= 0 {
		t.Fatalf("unbounded request: %f, %d, %v", bound, req.MaxOutputTokens, err)
	}
	if _, err = boundRequest(&req, price, .0001); !errors.Is(err, ErrTurnBudget) {
		t.Fatal("unaffordable input accepted")
	}
	if _, err = boundRequest(&req, nil, 100); !errors.Is(err, ErrTurnBudget) {
		t.Fatal("unpriced turn accepted")
	}
	reason := ""
	_, err = RunAgentLoop(context.Background(), nil, LoopConfig{Deadline: 10 * time.Millisecond, OnStop: func(s string) { reason = s }, Turn: func(ctx context.Context, _ LoopConfig, _ []LoopMessage) (ModelResponse, error) {
		<-ctx.Done()
		return ModelResponse{}, ctx.Err()
	}})
	if err != nil || reason != "deadline" {
		t.Fatalf("deadline: %s %v", reason, err)
	}
}
