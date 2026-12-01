package subagent

import (
	"context"
	"encoding/json"
	"strings"
	"sync"

	"argus-code/internal/agent"
	"argus-code/internal/modes"
	"argus-code/internal/permissions"
	"argus-code/internal/provider"
	"argus-code/internal/tools"
)

type Spawn struct {
	Manager *Manager
}

func (Spawn) Name() string { return "spawn_subagent" }
func (Spawn) Description() string {
	return "Spawn a read-only sub-agent for a focused sub-task; returns concise summary. Max 10 subagents."
}
func (Spawn) ReadOnly() bool  { return true }
func (Spawn) Dangerous() bool { return false }
func (Spawn) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"task":{"type":"string"},"model":{"type":"string"}},"required":["task"]}`)
}

func (s Spawn) Run(ctx context.Context, input json.RawMessage, tc *tools.Context) (tools.Result, error) {
	var args struct {
		Task  string `json:"task"`
		Model string `json:"model"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return tools.Result{Content: err.Error(), IsError: true}, nil
	}
	if strings.TrimSpace(args.Task) == "" {
		return tools.Result{Content: "empty task", IsError: true}, nil
	}
	if tc.Provider == nil {
		return tools.Result{Content: "no provider for sub-agent", IsError: true}, nil
	}
	mgr := s.Manager
	if mgr == nil {
		mgr = NewManager()
	}
	num, ok := mgr.Add(args.Task)
	if !ok {
		return tools.Result{Content: "max 10 subagents reached", IsError: true}, nil
	}
	if tc.Notice != nil {
		tc.Notice("subagent " + itoa(num) + " started: " + truncate(args.Task, 120))
	}

	model := tc.Model
	if args.Model != "" {
		model = args.Model
	}
	subTools := tools.DefaultRegistry()
	subCtx := &tools.Context{
		Workspace:   tc.Workspace,
		Mode:        modes.Plan,
		Permissions: tc.Permissions,
		Relevance:   tc.Relevance,
		Memory:      tc.Memory,
		Provider:    tc.Provider,
		Model:       model,
		Ask:         func(permissions.Action) permissions.Decision { return permissions.Allow },
	}
	cfg := agent.Config{
		Provider:    tc.Provider,
		Model:       model,
		System:      subSystem,
		Workspace:   tc.Workspace,
		Mode:        modes.Plan,
		Permissions: tc.Permissions,
		MaxSteps:    20,
		Tools:       subTools,
		ToolContext: subCtx,
	}

	rec, _ := mgr.Get(num)
	mu := &sync.Mutex{}
	ui := &recUI{mu: mu, rec: &rec}
	msgs := []provider.Message{{Role: provider.RoleUser, Text: args.Task}}
	_, res, err := agent.Run(ctx, ui, cfg, msgs)

	mgr.Update(num, func(r *Record) {
		r.Output = rec.Output
		r.Events = rec.Events
		r.EndedAt = now()
		if err != nil {
			r.Status = "error"
			r.Error = err.Error()
		} else {
			r.Status = "done"
			if strings.TrimSpace(res.Text) != "" {
				r.Output = strings.TrimSpace(res.Text)
			}
		}
	})
	if tc.Notice != nil {
		tc.Notice("subagent " + itoa(num) + " done")
	}
	if err != nil {
		return tools.Result{Content: err.Error(), IsError: true}, nil
	}
	return tools.Result{Content: strings.TrimSpace(res.Text)}, nil
}

const subSystem = `You are a read-only research sub-agent of Argus Code. Investigate the focused task, use read/grep/glob tools, return a concise factual summary. Do not modify anything. Do not read secrets.`
