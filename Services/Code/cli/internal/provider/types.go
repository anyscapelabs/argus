package provider

import "context"

type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

type ToolCall struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Input []byte `json:"input"`
}

type ToolResult struct {
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
	IsError   bool   `json:"is_error,omitempty"`
}

type Message struct {
	Role        Role         `json:"role"`
	Text        string       `json:"text,omitempty"`
	ToolCalls   []ToolCall   `json:"tool_calls,omitempty"`
	ToolResults []ToolResult `json:"tool_results,omitempty"`
}

type ToolSchema struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	InputSchema []byte `json:"input_schema"`
}

type Request struct {
	Model       string
	System      string
	Messages    []Message
	Tools       []ToolSchema
	MaxTokens   int
	Temperature *float64
	Effort      string
	Stop        []string
}

type EventType string

const (
	EventTextDelta   EventType = "text_delta"
	EventThinking    EventType = "thinking"
	EventToolCall    EventType = "tool_call"
	EventMessageStop EventType = "message_stop"
	EventUsage       EventType = "usage"
	EventError       EventType = "error"
)

type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

type Event struct {
	Type     EventType
	Text     string
	ToolCall *ToolCall
	Usage    *Usage
	Err      error
}

type Capabilities struct {
	Tools         bool `json:"tools"`
	Vision        bool `json:"vision"`
	Streaming     bool `json:"streaming"`
	Reasoning     bool `json:"reasoning"`
	ContextWindow int  `json:"context_window"`
}

type ModelInfo struct {
	ID           string       `json:"id"`
	Provider     string       `json:"provider"`
	DisplayName  string       `json:"display_name,omitempty"`
	Capabilities Capabilities `json:"capabilities"`
}

type Provider interface {
	Name() string
	Stream(ctx context.Context, req Request, emit func(Event)) error
	Capabilities(model string) Capabilities
	ListModels(ctx context.Context) ([]ModelInfo, error)
	CountTokens(text string) int
}

func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	n := len(text) / 4
	if n == 0 {
		n = 1
	}
	return n
}

func MessagesTokens(msgs []Message) int {
	total := 0
	for _, m := range msgs {
		total += EstimateTokens(m.Text)
		for _, tc := range m.ToolCalls {
			total += EstimateTokens(tc.Name) + EstimateTokens(string(tc.Input))
		}
		for _, tr := range m.ToolResults {
			total += EstimateTokens(tr.Content)
		}
	}
	return total
}
