package tools

import (
	"context"
	"encoding/json"
	"strings"

	"argus-code/internal/git"
	"argus-code/internal/permissions"
)

type GitTool struct{}

func (GitTool) Name() string { return "git" }
func (GitTool) Description() string {
	return "Run safe git operations. action: status|diff|log|branch|commit|push|init|remote. Push is safe (no force, protected-branch guard, secret scan)."
}
func (GitTool) ReadOnly() bool  { return false }
func (GitTool) Dangerous() bool { return true }
func (GitTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"action":{"type":"string"},"args":{"type":"array","items":{"type":"string"}},"message":{"type":"string"},"branch":{"type":"string"}},"required":["action"]}`)
}

func (GitTool) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	var args struct {
		Action  string   `json:"action"`
		Args    []string `json:"args"`
		Message string   `json:"message"`
		Branch  string   `json:"branch"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	dir := tc.Workspace
	readOnly := args.Action == "status" || args.Action == "diff" || args.Action == "log" || args.Action == "branch"
	if !allowed(tc, permissions.Action{Tool: "git", Command: args.Action, ReadOnly: readOnly, Dangerous: args.Action == "push" || args.Action == "commit"}) {
		return Result{Content: "permission denied", IsError: true}, nil
	}
	switch args.Action {
	case "status":
		out, err := git.Status(dir)
		return result(out, err), nil
	case "diff":
		out, err := git.Diff(dir, false)
		return result(out, err), nil
	case "branch":
		return Result{Content: git.Branch(dir)}, nil
	case "init":
		return result("", git.Init(ctx, dir)), nil
	case "commit":
		return result("", git.CommitAll(ctx, dir, args.Message)), nil
	case "push":
		if tc.Mode.ReadOnly() {
			return Result{Content: "read-only mode", IsError: true}, nil
		}
		if tc.Mode.AutoApprove() && (tc.Permissions == nil || !tc.Permissions.AllowPush) {
			return Result{Content: "push disabled in auto mode (enable --auto-push)", IsError: true}, nil
		}
		return result("", git.Push(ctx, dir, git.PushOptions{SetUpstream: true})), nil
	default:
		return Result{Content: "unknown git action " + args.Action, IsError: true}, nil
	}
}

func result(out string, err error) Result {
	if err != nil {
		return Result{Content: out + "\n" + err.Error(), IsError: true}
	}
	return Result{Content: strings.TrimSpace(out)}
}

type GitHubTool struct{}

func (GitHubTool) Name() string { return "github" }
func (GitHubTool) Description() string {
	return "GitHub operations. action: status|pr. Uses gh CLI; token from GITHUB_TOKEN in .env."
}
func (GitHubTool) ReadOnly() bool  { return false }
func (GitHubTool) Dangerous() bool { return true }
func (GitHubTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"action":{"type":"string"},"title":{"type":"string"},"body":{"type":"string"},"draft":{"type":"boolean"}},"required":["action"]}`)
}

func (GitHubTool) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	var args struct {
		Action string `json:"action"`
		Title  string `json:"title"`
		Body   string `json:"body"`
		Draft  bool   `json:"draft"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	if !allowed(tc, permissions.Action{Tool: "github", Command: args.Action, Dangerous: args.Action == "pr"}) {
		return Result{Content: "permission denied", IsError: true}, nil
	}
	switch args.Action {
	case "status":
		out, err := git.GHAuthStatus(ctx)
		return result(out, err), nil
	case "pr":
		if tc.Mode.ReadOnly() {
			return Result{Content: "read-only mode", IsError: true}, nil
		}
		out, err := git.CreatePR(ctx, tc.Workspace, args.Title, args.Body, args.Draft)
		return result(out, err), nil
	default:
		return Result{Content: "unknown github action " + args.Action, IsError: true}, nil
	}
}
