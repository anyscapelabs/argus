package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

type OpenAICompatible struct {
	Name_    string
	APIKey   string
	BaseURL  string
	Headers  map[string]string
	Timeout  time.Duration
	MaxRetry int
	Org      string
	HTTP     *http.Client
}

func NewOpenAICompatible(name, apiKey, baseURL string, headers map[string]string, timeout time.Duration) *OpenAICompatible {
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	if name == "" {
		name = "openai"
	}
	return &OpenAICompatible{
		Name_:    name,
		APIKey:   apiKey,
		BaseURL:  strings.TrimRight(baseURL, "/"),
		Headers:  headers,
		Timeout:  timeout,
		HTTP:     &http.Client{Timeout: timeout},
		MaxRetry: 3,
	}
}

func (o *OpenAICompatible) Name() string { return o.Name_ }

func (o *OpenAICompatible) CountTokens(text string) int { return EstimateTokens(text) }

func (o *OpenAICompatible) Capabilities(model string) Capabilities {
	return Capabilities{Tools: true, Vision: true, Streaming: true, ContextWindow: 128000}
}

func (o *OpenAICompatible) ListModels(ctx context.Context) ([]ModelInfo, error) {
	url := o.BaseURL + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	o.applyAuth(req)
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, &HTTPError{Status: resp.StatusCode, Msg: strings.TrimSpace(string(data))}
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}
	var out []ModelInfo
	for _, m := range payload.Data {
		out = append(out, ModelInfo{ID: m.ID, Provider: o.Name_, Capabilities: o.Capabilities(m.ID)})
	}
	return out, nil
}

func (o *OpenAICompatible) applyAuth(req *http.Request) {
	req.Header.Set("Content-Type", "application/json")
	if o.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.APIKey)
	}
	if o.Org != "" {
		req.Header.Set("OpenAI-Organization", o.Org)
	}
	for k, v := range o.Headers {
		req.Header.Set(k, v)
	}
}

func (o *OpenAICompatible) Stream(ctx context.Context, req Request, emit func(Event)) error {
	body, err := o.buildBody(req)
	if err != nil {
		return err
	}
	url := o.BaseURL + "/chat/completions"
	var lastErr error
	for attempt := 0; attempt <= o.MaxRetry; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff(attempt)):
			}
		}
		err = o.doStream(ctx, url, body, emit)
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

type toolAccum struct {
	id   string
	name string
	buf  strings.Builder
}

func (o *OpenAICompatible) doStream(ctx context.Context, url string, body []byte, emit func(Event)) error {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	httpReq.Header.Set("Accept", "text/event-stream")
	o.applyAuth(httpReq)
	resp, err := o.HTTP.Do(httpReq)
	if err != nil {
		return &HTTPError{Retryable: true, Msg: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		retryable := resp.StatusCode == 429 || resp.StatusCode >= 500
		return &HTTPError{Status: resp.StatusCode, Retryable: retryable, Msg: strings.TrimSpace(string(data))}
	}

	acc := map[int]*toolAccum{}
	err = streamSSE(resp.Body, func(event, data string) {
		trimmed := strings.TrimSpace(data)
		if trimmed == "" {
			return
		}
		if trimmed == "[DONE]" {
			return
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					Reasoning string `json:"reasoning"`
					ReasoningContent string `json:"reasoning_content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Type     string `json:"type"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int `json:"prompt_tokens"`
				CompletionTokens int `json:"completion_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(trimmed), &chunk) != nil {
			return
		}
		if len(chunk.Choices) > 0 {
			d := chunk.Choices[0].Delta
			if d.Content != "" {
				emit(Event{Type: EventTextDelta, Text: d.Content})
			}
			if d.Reasoning != "" {
				emit(Event{Type: EventThinking, Text: d.Reasoning})
			}
			if d.ReasoningContent != "" {
				emit(Event{Type: EventThinking, Text: d.ReasoningContent})
			}
			for _, tc := range d.ToolCalls {
				a := acc[tc.Index]
				if a == nil {
					a = &toolAccum{}
					acc[tc.Index] = a
				}
				if tc.ID != "" {
					a.id = tc.ID
				}
				if tc.Function.Name != "" {
					a.name = tc.Function.Name
				}
				a.buf.WriteString(tc.Function.Arguments)
			}
		}
		if chunk.Usage != nil {
			emit(Event{Type: EventUsage, Usage: &Usage{InputTokens: chunk.Usage.PromptTokens, OutputTokens: chunk.Usage.CompletionTokens}})
		}
	})
	if err != nil {
		return err
	}
	for _, a := range acc {
		input := a.buf.String()
		if strings.TrimSpace(input) == "" {
			input = "{}"
		}
		emit(Event{Type: EventToolCall, ToolCall: &ToolCall{ID: a.id, Name: a.name, Input: []byte(input)}})
	}
	emit(Event{Type: EventMessageStop})
	return nil
}

func (o *OpenAICompatible) buildBody(req Request) ([]byte, error) {
	var messages []map[string]any
	if req.System != "" {
		messages = append(messages, map[string]any{"role": "system", "content": req.System})
	}
	for _, m := range req.Messages {
		messages = append(messages, openAIMessages(m)...)
	}
	body := map[string]any{
		"model":          req.Model,
		"messages":       messages,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if req.Effort != "" {
		body["reasoning_effort"] = strings.ToLower(req.Effort)
	}
	if len(req.Tools) > 0 {
		var tools []map[string]any
		for _, t := range req.Tools {
			var schema any = map[string]any{"type": "object", "properties": map[string]any{}}
			if len(t.InputSchema) > 0 {
				_ = json.Unmarshal(t.InputSchema, &schema)
			}
			tools = append(tools, map[string]any{
				"type":     "function",
				"function": map[string]any{"name": t.Name, "description": t.Description, "parameters": schema},
			})
		}
		body["tools"] = tools
	}
	return json.Marshal(body)
}

func openAIMessages(m Message) []map[string]any {
	switch m.Role {
	case RoleSystem:
		return []map[string]any{{"role": "system", "content": m.Text}}
	case RoleTool:
		var out []map[string]any
		for _, tr := range m.ToolResults {
			out = append(out, map[string]any{"role": "tool", "tool_call_id": tr.ToolUseID, "content": tr.Content})
		}
		return out
	case RoleAssistant:
		msg := map[string]any{"role": "assistant", "content": m.Text}
		if len(m.ToolCalls) > 0 {
			var calls []map[string]any
			for _, tc := range m.ToolCalls {
				args := string(tc.Input)
				if args == "" {
					args = "{}"
				}
				calls = append(calls, map[string]any{
					"id":       tc.ID,
					"type":     "function",
					"function": map[string]any{"name": tc.Name, "arguments": args},
				})
			}
			msg["tool_calls"] = calls
		}
		return []map[string]any{msg}
	default:
		return []map[string]any{{"role": "user", "content": m.Text}}
	}
}
