package provider

import (
	"context"
	"strings"
)

type Mock struct {
	name    string
	replies []string
}

func NewMock(name string) *Mock {
	if name == "" {
		name = "mock"
	}
	return &Mock{name: name, replies: []string{"mock response"}}
}

func (m *Mock) Name() string { return m.name }

func (m *Mock) Stream(ctx context.Context, req Request, emit func(Event)) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	text := m.replies[0]
	if len(req.Messages) > 0 {
		last := req.Messages[len(req.Messages)-1]
		if strings.TrimSpace(last.Text) != "" {
			text = "ok: " + last.Text
		}
	}
	emit(Event{Type: EventTextDelta, Text: text})
	emit(Event{Type: EventUsage, Usage: &Usage{InputTokens: EstimateTokens(text), OutputTokens: EstimateTokens(text)}})
	emit(Event{Type: EventMessageStop})
	return nil
}

func (m *Mock) Capabilities(model string) Capabilities {
	return Capabilities{Tools: true, Streaming: true, ContextWindow: 32000}
}

func (m *Mock) ListModels(ctx context.Context) ([]ModelInfo, error) {
	return []ModelInfo{{ID: "test", Provider: m.name, DisplayName: m.name + "/test", Capabilities: m.Capabilities("test")}}, nil
}

func (m *Mock) CountTokens(text string) int { return EstimateTokens(text) }
