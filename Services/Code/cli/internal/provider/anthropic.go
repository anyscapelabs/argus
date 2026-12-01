package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Anthropic struct {
	APIKey   string
	BaseURL  string
	Headers  map[string]string
	Timeout  time.Duration
	MaxRetry int
	Version  string
	HTTP     *http.Client
}

func NewAnthropic(apiKey, baseURL string, headers map[string]string, timeout time.Duration) *Anthropic {
	if baseURL == "" {
		baseURL = "https://api.anthropic.com"
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	return &Anthropic{
		APIKey:   apiKey,
		BaseURL:  strings.TrimRight(baseURL, "/"),
		Headers:  headers,
		Timeout:  timeout,
		Version:  "2023-06-01",
		HTTP:     &http.Client{Timeout: timeout},
		MaxRetry: 3,
	}
}

func (a *Anthropic) Name() string { return "anthropic" }

func (a *Anthropic) CountTokens(text string) int { return EstimateTokens(text) }

func (a *Anthropic) Capabilities(model string) Capabilities {
	ctx := 200000
	if strings.Contains(model, "haiku") {
		ctx = 200000
	}
	return Capabilities{Tools: true, Vision: true, Streaming: true, Reasoning: true, ContextWindow: ctx}
}

func (a *Anthropic) ListModels(ctx context.Context) ([]ModelInfo, error) {
	return []ModelInfo{
		{ID: "claude-sonnet-4-6", Provider: "anthropic", Capabilities: a.Capabilities("claude-sonnet-4-6")},
		{ID: "claude-opus-4-6", Provider: "anthropic", Capabilities: a.Capabilities("claude-opus-4-6")},
		{ID: "claude-haiku-4-5", Provider: "anthropic", Capabilities: a.Capabilities("claude-haiku-4-5")},
	}, nil
}

func (a *Anthropic) Stream(ctx context.Context, req Request, emit func(Event)) error {
	body, err := a.buildBody(req)
	if err != nil {
		return err
	}
	url := a.BaseURL + "/v1/messages"
	var lastErr error
	for attempt := 0; attempt <= a.MaxRetry; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff(attempt)):
			}
		}
		err = a.doStream(ctx, url, body, emit)
		if err == nil {
			return nil
		}
		lastErr = err
		if !retryable(err) {
			return err
		}
	}
	return lastErr
}

func (a *Anthropic) doStream(ctx context.Context, url string, body []byte, emit func(Event)) error {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("anthropic-version", a.Version)
	if a.APIKey != "" {
		httpReq.Header.Set("x-api-key", a.APIKey)
	}
	for k, v := range a.Headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := a.HTTP.Do(httpReq)
	if err != nil {
		return &HTTPError{Retryable: true, Msg: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		retryable := resp.StatusCode == 429 || resp.StatusCode >= 500
		return &HTTPError{Status: resp.StatusCode, Retryable: retryable, Msg: strings.TrimSpace(string(data))}
	}

	type block struct {
		kind string
		id   string
		name string
		buf  strings.Builder
	}
	blocks := map[int]*block{}

	err = streamSSE(resp.Body, func(event, data string) {
		if data == "" || data == "[DONE]" {
			return
		}
		var ev struct {
			Type         string `json:"type"`
			Index        int    `json:"index"`
			ContentBlock struct {
				Type  string          `json:"type"`
				ID    string          `json:"id"`
				Name  string          `json:"name"`
				Text  string          `json:"text"`
				Input json.RawMessage `json:"input"`
			} `json:"content_block"`
			Delta struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Thinking    string `json:"thinking"`
				PartialJSON string `json:"partial_json"`
			} `json:"delta"`
			Usage *struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
			Message *struct {
				Usage *struct {
					InputTokens  int `json:"input_tokens"`
					OutputTokens int `json:"output_tokens"`
				} `json:"usage"`
			} `json:"message"`
			Error *struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(data), &ev) != nil {
			return
		}
		switch ev.Type {
		case "content_block_start":
			blocks[ev.Index] = &block{kind: ev.ContentBlock.Type, id: ev.ContentBlock.ID, name: ev.ContentBlock.Name}
		case "content_block_delta":
			b := blocks[ev.Index]
			if b == nil {
				b = &block{}
				blocks[ev.Index] = b
			}
			switch ev.Delta.Type {
			case "text_delta":
				emit(Event{Type: EventTextDelta, Text: ev.Delta.Text})
			case "thinking_delta":
				emit(Event{Type: EventThinking, Text: ev.Delta.Thinking})
			case "input_json_delta":
				b.buf.WriteString(ev.Delta.PartialJSON)
			}
		case "content_block_stop":
			b := blocks[ev.Index]
			if b != nil && b.kind == "tool_use" {
				input := b.buf.String()
				if strings.TrimSpace(input) == "" {
					input = "{}"
				}
				emit(Event{Type: EventToolCall, ToolCall: &ToolCall{ID: b.id, Name: b.name, Input: []byte(input)}})
			}
			delete(blocks, ev.Index)
		case "message_start":
			if ev.Message != nil && ev.Message.Usage != nil {
				emit(Event{Type: EventUsage, Usage: &Usage{InputTokens: ev.Message.Usage.InputTokens, OutputTokens: ev.Message.Usage.OutputTokens}})
			}
		case "message_delta":
			if ev.Usage != nil {
				emit(Event{Type: EventUsage, Usage: &Usage{InputTokens: ev.Usage.InputTokens, OutputTokens: ev.Usage.OutputTokens}})
			}
		case "message_stop":
			emit(Event{Type: EventMessageStop})
		case "error":
			if ev.Error != nil {
				emit(Event{Type: EventError, Err: fmt.Errorf("%s: %s", ev.Error.Type, ev.Error.Message)})
			}
		}
	})
	return err
}

func (a *Anthropic) buildBody(req Request) ([]byte, error) {
	maxTokens := req.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 8192
	}
	body := map[string]any{
		"model":      req.Model,
		"max_tokens": maxTokens,
		"stream":     true,
		"messages":   anthropicMessages(req.Messages),
	}
	if req.System != "" {
		body["system"] = req.System
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if req.Effort != "" {
		switch strings.ToLower(req.Effort) {
		case "low":
			body["max_tokens"] = maxTokens
		case "high":
			if mt, ok := body["max_tokens"].(int); ok && mt < 16384 {
				body["max_tokens"] = 16384
			}
		}
	}
	if len(req.Tools) > 0 {
		var tools []map[string]any
		for _, t := range req.Tools {
			var schema any = map[string]any{"type": "object", "properties": map[string]any{}}
			if len(t.InputSchema) > 0 {
				_ = json.Unmarshal(t.InputSchema, &schema)
			}
			tools = append(tools, map[string]any{"name": t.Name, "description": t.Description, "input_schema": schema})
		}
		body["tools"] = tools
	}
	return json.Marshal(body)
}

func anthropicMessages(msgs []Message) []map[string]any {
	var out []map[string]any
	for _, m := range msgs {
		switch m.Role {
		case RoleSystem:
			continue
		case RoleTool:
			var blocks []map[string]any
			for _, tr := range m.ToolResults {
				blocks = append(blocks, map[string]any{
					"type":        "tool_result",
					"tool_use_id": tr.ToolUseID,
					"content":     tr.Content,
					"is_error":    tr.IsError,
				})
			}
			out = append(out, map[string]any{"role": "user", "content": blocks})
		case RoleAssistant:
			var blocks []map[string]any
			if m.Text != "" {
				blocks = append(blocks, map[string]any{"type": "text", "text": m.Text})
			}
			for _, tc := range m.ToolCalls {
				var input any = map[string]any{}
				if len(tc.Input) > 0 {
					_ = json.Unmarshal(tc.Input, &input)
				}
				blocks = append(blocks, map[string]any{"type": "tool_use", "id": tc.ID, "name": tc.Name, "input": input})
			}
			if len(blocks) == 0 {
				blocks = append(blocks, map[string]any{"type": "text", "text": ""})
			}
			out = append(out, map[string]any{"role": "assistant", "content": blocks})
		default:
			out = append(out, map[string]any{"role": "user", "content": m.Text})
		}
	}
	return out
}
