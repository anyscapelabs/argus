package Chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anyscapelabs/argus/Protocol"
	"github.com/anyscapelabs/argus/Services/Browser"
	"github.com/anyscapelabs/argus/Services/Permission"
	"github.com/anyscapelabs/argus/Services/Shared"
)

func runBrowserTaskTool(
	s *Service,
	ctx context.Context,
	runID, agentID, agentName string,
	call Protocol.ToolCall,
	result resultFn,
	activity activityFn,
) Protocol.Block {
	if s.Browser == nil || !s.Browser.TaskAvailable() {
		return result("browser_task: the autonomous browser sidecar is not bundled with this build", true)
	}
	if s.Permissions != nil && !s.Permissions.IsBrowserAllowed(agentID) {
		return result("browser_task: browser use is turned off for this agent in Settings", true)
	}
	var input struct {
		Task string `json:"task"`
	}
	if err := json.Unmarshal([]byte(call.Input), &input); err != nil {
		return result("invalid tool input: could not parse the browser_task arguments", true)
	}
	task := strings.TrimSpace(input.Task)
	if task == "" {
		return result("invalid tool input: browser_task needs a task", true)
	}

	// One approval covers the run: the sidecar decides its own steps, so there
	// is no host-level choke point to ask at later.
	decision, err := Permission.Request(ctx, s.Permissions, agentID, agentName,
		Permission.BrowserTool, "run an autonomous browser task: "+task)
	if err != nil {
		return result("the approval request was cancelled", true)
	}
	switch decision {
	case Permission.Deny:
		return result("browser_task: the user declined the autonomous browser run", true)
	case Permission.Deferred:
		return result(Permission.DeferralNoticeText(Permission.BrowserTool, task), true)
	}

	summary := "browser_task: " + truncateRunes(task, 80)
	activity("tool_started", summary)
	defer activity("tool_finished", summary)

	routerURL := s.routerBaseURL()
	apiKey, keyErr := getKey(Shared.RouterProviderID)
	if routerURL == "" || keyErr != nil || strings.TrimSpace(apiKey) == "" {
		return result("browser_task: connect your Argus account before running an autonomous browser task", true)
	}
	model := strings.TrimPrefix(Shared.RouterAutoModelRef, Shared.RouterProviderID+"/")
	report, err := s.Browser.Task(ctx, task, Browser.TaskCredentials{
		RouterURL: routerURL, APIKey: apiKey, Model: model,
	})
	if err != nil {
		return result("browser_task failed: "+err.Error(), true)
	}
	text := strings.TrimSpace(report.Result)
	if text == "" {
		text = "The autonomous browser task finished."
	}
	if report.Steps > 0 {
		text += fmt.Sprintf("\n\n(completed in %d steps)", report.Steps)
	}
	return result(text, false)
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
