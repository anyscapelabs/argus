package Chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anyscapelabs/argus/Protocol"
	"github.com/anyscapelabs/argus/Services/Permission"
)

var delegateCodeToolDef = Protocol.ToolDef{
	Name:        "delegate_code",
	Description: "Delegate a focused software task to the bundled Argus Code agent. It uses the same Argus account and automatic model selection, works only inside the supplied workspace, and returns its report here. Use mode plan to inspect and propose changes without modifying files. Build mode needs the user's approval before Argus Code can change files or run development commands.",
	Schema:      json.RawMessage(`{"type":"object","properties":{"task":{"type":"string","description":"Focused coding task for Argus Code"},"workspace":{"type":"string","description":"Existing project folder, absolute or relative to the desktop process"},"mode":{"type":"string","enum":["plan","build"],"description":"plan is read-only; build may modify the workspace after approval"}},"required":["task","workspace"]}`),
}

func runDelegateCodeTool(s *Service, ctx context.Context, _ string, agentID, agentName string, call Protocol.ToolCall, result resultFn, activity activityFn) Protocol.Block {
	var input struct {
		Task      string `json:"task"`
		Workspace string `json:"workspace"`
		Mode      string `json:"mode"`
	}
	if err := json.Unmarshal([]byte(call.Input), &input); err != nil {
		return result("invalid tool input: could not parse the coding task", true)
	}
	input.Task = strings.TrimSpace(input.Task)
	input.Workspace = strings.TrimSpace(input.Workspace)
	if input.Task == "" || input.Workspace == "" {
		return result("task and workspace are required", true)
	}
	allowChanges := strings.EqualFold(strings.TrimSpace(input.Mode), "build")
	if allowChanges {
		summary := fmt.Sprintf("Argus Code may edit files and run development commands in %s for: %s", input.Workspace, input.Task)
		decision, err := Permission.Request(ctx, s.Permissions, agentID, agentName, Permission.CodeDelegateTool, summary)
		if err != nil {
			return result("the coding-agent permission request was cancelled", true)
		}
		if decision == Permission.Deny {
			return result("The user declined the coding-agent handoff. Continue without modifying the project.", true)
		}
		if decision == Permission.Deferred {
			return result(Permission.DeferralNoticeText(Permission.CodeDelegateTool, summary), true)
		}
	}
	if s.Code == nil {
		return result("Argus Code is not available in this installation", true)
	}
	activity("tool_started", "Argus Code: "+input.Task)
	report, err := s.Code.Delegate(ctx, input.Workspace, input.Task, allowChanges)
	activity("tool_finished", "Argus Code finished")
	if err != nil {
		return result(err.Error(), true)
	}
	return result(fmt.Sprintf("Argus Code report (model: %s; mode: %s; tokens: %d in / %d out):\n%s", report.Model, report.Mode, report.TokensIn, report.TokensOut, report.Result), false)
}
