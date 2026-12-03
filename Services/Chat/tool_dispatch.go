package Chat

import (
	"context"
	"fmt"
	"strings"

	"github.com/anyscapelabs/argus/Protocol"
	"github.com/anyscapelabs/argus/Services/Location"
	"github.com/anyscapelabs/argus/Services/Permission"
	"github.com/anyscapelabs/argus/Services/Shared"
)

type resultFn = func(text string, isError bool) Protocol.Block

type activityFn = func(kind, command string)

type toolRunner func(
	s *Service,
	ctx context.Context,
	runID, agentID, agentName string,
	call Protocol.ToolCall,
	result resultFn,
	activity activityFn,
) Protocol.Block

// toolRunners is the registry: each static tool owns one executor. The MCP
// dynamic namespace stays outside it — those names arrive at runtime and run
// through runMCPDynamicTool below.
var toolRunners = map[string]toolRunner{
	"get_time_and_location":  runTimeLocationTool,
	"ask_user":               runAskUserTool,
	"set_agent_name":         runAgentNameTool,
	"read_file":              runFileToolDispatch,
	"write_file":             runFileToolDispatch,
	"edit_file":              runFileToolDispatch,
	"grep_files":             runFileToolDispatch,
	"remember":               runRememberTool,
	"forget":                 runForgetTool,
	"recall_memories":        runRecallMemoriesTool,
	"reflect":                runReflectTool,
	"schedule_reminder":      runScheduleReminderTool,
	"create_routine":         runCreateRoutineTool,
	"list_scheduled":         runListScheduledTool,
	"cancel_scheduled":       runCancelScheduledTool,
	"web_search":             runWebSearchTool,
	"connect_mcp":            runConnectMCPTool,
	"conversation_read":      runConversationReadTool,
	"react_to_message":       runReactToMessageTool,
	"write_artifact":         runWriteArtifactTool,
	"create_slides":          runCreateSlidesToolDispatch,
	"browser":                runBrowserTool,
	"browser_task":           runBrowserTaskTool,
	Permission.TerminalTool:  runTerminalTool,
	Permission.EmailSendTool: runEmailSendTool,
	"delegate_code":          runDelegateCodeTool,
}

// The shared permission gate must run before any of the three file operations.
func runFileToolDispatch(
	s *Service,
	ctx context.Context,
	_ string,
	agentID, agentName string,
	call Protocol.ToolCall,
	result resultFn,
	activity activityFn,
) Protocol.Block {
	return s.runFileTool(ctx, call, result, activity, agentID, agentName)
}

// Each runner performs its own permission check before executing anything.
func (s *Service) runTool(ctx context.Context, runID, agentID, agentName string, call Protocol.ToolCall) Protocol.Block {
	result := resultFn(func(text string, isError bool) Protocol.Block {
		limit := maxResultChars(call.Name)
		if n := len(text); n > limit {
			head := strings.ToValidUTF8(text[:limit], "")
			text = head + fmt.Sprintf("\n[…tool output truncated: showing %d of %d characters]", len(head), n)
		}
		return Protocol.Block{
			Type:      Protocol.BlockToolResult,
			ToolRefID: call.ID,
			ToolName:  call.Name,
			Text:      text,
			IsError:   isError,
		}
	})
	activity := activityFn(func(kind, command string) {
		s.Core.EmitEvent(Shared.EventActivity, Shared.ActivityView{
			AgentID: agentID,
			RunID:   runID,
			Kind:    kind,
			Tool:    call.Name,
			Command: command,
		})
	})

	if !call.Valid {
		return result(invalidCallMessage(call.Name), true)
	}
	switch call.Name {
	case "create_responsibility", "update_responsibility", "list_responsibilities":
		text, err := s.responsibilityTool(ctx, agentID, call)
		if err != nil {
			return result(err.Error(), true)
		}
		return result(text, false)
	}
	if turn, _ := ctx.Value(goalTurnKey{}).(goalTurn); turn.notice && (call.Name == Permission.EmailSendTool || strings.Contains(call.Name, "__")) {
		return result("Use the responsibility approval card for this action.", true)
	}
	if isTeamTool(call.Name) {
		return runTeamTool(s, ctx, runID, agentID, agentName, call, result, activity)
	}
	if run, ok := toolRunners[call.Name]; ok {
		return run(s, ctx, runID, agentID, agentName, call, result, activity)
	}
	// Connector tools keep their namespace out of the static registry: a
	// server publishing hundreds of schemas must not be re-registered per
	// session, and a collision with a static name loses to the static tool.
	if found, blk := s.runMCPDynamicTool(ctx, agentID, call, result); found {
		return blk
	}
	return result("unknown tool: "+call.Name, true)
}

func runConversationReadTool(
	s *Service,
	_ context.Context,
	_ string,
	agentID string,
	_ string,
	call Protocol.ToolCall,
	result resultFn,
	activity activityFn,
) Protocol.Block {
	return s.runConversationRead(agentID, call, result, activity)
}

func runCreateSlidesToolDispatch(
	s *Service,
	_ context.Context,
	_ string,
	agentID string,
	_ string,
	call Protocol.ToolCall,
	result resultFn,
	activity activityFn,
) Protocol.Block {
	return s.runCreateSlidesTool(call, agentID, result, activity)
}

func runWriteArtifactTool(
	s *Service,
	_ context.Context,
	_ string,
	agentID string,
	_ string,
	call Protocol.ToolCall,
	result resultFn,
	activity activityFn,
) Protocol.Block {
	return s.runArtifactTool(call, agentID, result, activity)
}

func runBrowserTool(
	s *Service,
	ctx context.Context,
	runID, agentID, agentName string,
	call Protocol.ToolCall,
	result resultFn,
	activity activityFn,
) Protocol.Block {
	return s.runBrowser(ctx, runID, agentID, agentName, call, result, activity)
}

// runTimeLocationTool answers get_time_and_location; it is free and needs no
// approval, so the runner runs before the model ever pays a permission round.
func runTimeLocationTool(
	s *Service,
	ctx context.Context,
	_ string,
	_ string,
	_ string,
	_ Protocol.ToolCall,
	result resultFn,
	activity activityFn,
) Protocol.Block {
	activity("tool_started", "")
	info := Location.Current(ctx, s.Core.DB)
	activity("tool_finished", "")
	return result(info.ToolResult(), false)
}
