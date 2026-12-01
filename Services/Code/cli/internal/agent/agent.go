package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	agentctx "argus-code/internal/context"
	"argus-code/internal/modes"
	"argus-code/internal/permissions"
	"argus-code/internal/provider"
	"argus-code/internal/secrets"
	"argus-code/internal/tools"
)

type UI interface {
	Thinking(s string)
	StreamText(s string)
	ToolStart(name, input string)
	ToolResult(name string, res tools.Result)
	AskPermission(a permissions.Action) permissions.Decision
	Notice(s string)
}

type Config struct {
	Provider      provider.Provider
	Model         string
	System        string
	Workspace     string
	Mode          modes.Mode
	Permissions   *permissions.Engine
	MaxSteps      int
	MaxTokens     int
	Temperature   *float64
	Effort        string
	Tools         *tools.Registry
	ToolContext   *tools.Context
	ContextWindow int
	AutoCompact   bool
	OnMessage     func(provider.Message)
	Snapshot      func(tool string, input []byte)
}

type Result struct {
	Text      string
	Steps     int
	ToolCalls int
	UsageIn   int
	UsageOut  int
	Stopped   string
}

func Run(ctx context.Context, ui UI, cfg Config, messages []provider.Message) ([]provider.Message, Result, error) {
	maxSteps := cfg.MaxSteps
	if maxSteps <= 0 {
		maxSteps = 50
	}
	res := Result{}
	registerTools(cfg)

	for step := 0; step < maxSteps; step++ {
		res.Steps++
		if cfg.AutoCompact {
			messages = maybeCompact(messages, cfg.ContextWindow)
		}
		req := provider.Request{
			Model:       cfg.Model,
			System:      cfg.System,
			Messages:    messages,
			MaxTokens:   cfg.MaxTokens,
			Temperature: cfg.Temperature,
			Effort:      cfg.Effort,
		}
		if cfg.Tools != nil && !cfg.Mode.ReadOnly() {
			req.Tools = cfg.Tools.Schemas()
		} else if cfg.Tools != nil {
			req.Tools = readOnlySchemas(cfg.Tools)
		}

		var textBuf strings.Builder
		var toolCalls []provider.ToolCall
		err := cfg.Provider.Stream(ctx, req, func(ev provider.Event) {
			switch ev.Type {
			case provider.EventTextDelta:
				textBuf.WriteString(ev.Text)
				if ui != nil {
					ui.StreamText(ev.Text)
				}
			case provider.EventToolCall:
				if ev.ToolCall != nil {
					toolCalls = append(toolCalls, *ev.ToolCall)
				}
			case provider.EventThinking:
				if ui != nil {
					ui.Thinking(ev.Text)
				}
			case provider.EventUsage:
				if ev.Usage != nil {
					res.UsageIn += ev.Usage.InputTokens
					res.UsageOut += ev.Usage.OutputTokens
				}
			case provider.EventError:
				if ev.Err != nil && ui != nil {
					ui.Notice("provider error: " + secrets.Redact(ev.Err.Error()))
				}
			}
		})
		if err != nil {
			return messages, res, err
		}

		assistant := provider.Message{Role: provider.RoleAssistant, Text: textBuf.String(), ToolCalls: toolCalls}
		messages = append(messages, assistant)
		if cfg.OnMessage != nil {
			cfg.OnMessage(assistant)
		}
		res.Text = textBuf.String()

		if len(toolCalls) == 0 {
			res.Stopped = "end"
			return messages, res, nil
		}

		var results []provider.ToolResult
		for _, tc := range toolCalls {
			res.ToolCalls++
			tr := executeTool(ctx, ui, cfg, tc)
			results = append(results, tr)
		}
		toolMsg := provider.Message{Role: provider.RoleTool, ToolResults: results}
		messages = append(messages, toolMsg)
		if cfg.OnMessage != nil {
			cfg.OnMessage(toolMsg)
		}
		if ctx.Err() != nil {
			res.Stopped = "cancelled"
			return messages, res, ctx.Err()
		}
	}
	res.Stopped = "max_steps"
	return messages, res, nil
}

func executeTool(ctx context.Context, ui UI, cfg Config, tc provider.ToolCall) provider.ToolResult {
	if ui != nil {
		ui.ToolStart(tc.Name, prettyInput(tc.Input))
	}
	tool, ok := cfg.Tools.Get(tc.Name)
	if !ok {
		tr := provider.ToolResult{ToolUseID: tc.ID, Content: "unknown tool " + tc.Name, IsError: true}
		if ui != nil {
			ui.ToolResult(tc.Name, tools.Result{Content: tr.Content, IsError: true})
		}
		return tr
	}
	if cfg.Mode.ReadOnly() && !tool.ReadOnly() {
		tr := provider.ToolResult{ToolUseID: tc.ID, Content: "read-only mode: tool not permitted", IsError: true}
		if ui != nil {
			ui.ToolResult(tc.Name, tools.Result{Content: tr.Content, IsError: true})
		}
		return tr
	}
	if !tool.ReadOnly() && cfg.Snapshot != nil {
		cfg.Snapshot(tc.Name, tc.Input)
	}
	out, err := tool.Run(ctx, tc.Input, cfg.ToolContext)
	content := out.Content
	if err != nil {
		content = err.Error()
		out.IsError = true
	}
	content = secrets.Redact(agentctx.TruncateResult(content, 30000))
	if ui != nil {
		ui.ToolResult(tc.Name, tools.Result{Content: content, IsError: out.IsError})
	}
	return provider.ToolResult{ToolUseID: tc.ID, Content: content, IsError: out.IsError}
}

func prettyInput(b []byte) string {
	var v any
	if json.Unmarshal(b, &v) == nil {
		out, _ := json.Marshal(v)
		return string(out)
	}
	return string(b)
}

func registerTools(cfg Config) {
	if cfg.ToolContext == nil {
		return
	}
	cfg.ToolContext.Permissions = cfg.Permissions
	cfg.ToolContext.Mode = cfg.Mode
	cfg.ToolContext.Workspace = cfg.Workspace
}

func readOnlySchemas(r *tools.Registry) []provider.ToolSchema {
	var out []provider.ToolSchema
	for _, t := range r.All() {
		if t.ReadOnly() {
			out = append(out, provider.ToolSchema{Name: t.Name(), Description: t.Description(), InputSchema: t.Schema()})
		}
	}
	return out
}

func maybeCompact(msgs []provider.Message, contextWindow int) []provider.Message {
	if contextWindow <= 0 {
		contextWindow = 128000
	}
	if provider.MessagesTokens(msgs) < contextWindow*3/4 {
		return msgs
	}
	return agentctx.Compact(msgs, 6)
}

func FormatUsage(in, out int) string { return fmt.Sprintf("↑%d ↓%d", in, out) }
