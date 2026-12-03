package Chat

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/anyscapelabs/argus/Protocol"
	"github.com/anyscapelabs/argus/Services/Shared"
)

const goalProperties = `"title":{"type":"string"},"goal":{"type":"string"},"success_criteria":{"type":"array","items":{"type":"string"}},"triggers":{"type":"array","items":{"type":"object","properties":{"type":{"type":"string","enum":["event","schedule"]},"at":{"type":"integer","description":"For a one-off trigger only: Unix milliseconds from get_time_and_location. Omit the schedule object when using at."},"schedule":{"type":"object","description":"For repeating triggers. Use freq=daily|weekdays|weekly|monthly|interval. time is required as HH:MM for daily/weekdays/weekly/monthly. freq=interval needs every_minutes and must NOT set time. Never use freq=every or an empty time."},"event":{"type":"string","enum":["gmail.email_received","mcp.connected","approval.resolved","user.replied"]},"filter":{"type":"object","description":"Exact fields: from or thread_id for Gmail"}},"required":["type"]}}`
const progressSchema = `{"type":"object","properties":{"done":{"type":"integer"},"target":{"type":"integer"},"unit":{"type":"string"}},"required":["done","target","unit"]}`

var goalTools = []Protocol.ToolDef{
	{Name: "create_responsibility", Description: "Track a finite goal, with evidence and a deadline. Set target to the requested quantity. For a direct request copy the current user message into request_quote; omit for suggestions. For future work supply the time/event trigger now. Call get_time_and_location first and use its 'Unix ms now' value as the anchor: never compute epoch by hand. Omit deadline_at unless the user gave an explicit deadline; when supplied it must be in the future and within 90 days.", Schema: json.RawMessage(`{"type":"object","properties":{` + goalProperties + `,"request_quote":{"type":"string"},"target":{"type":"integer"},"unit":{"type":"string"},"tool_scope":{"type":"array","items":{"type":"string"}},"deadline_at":{"type":"integer","description":"Unix milliseconds in the future, within 90 days; omit to default to 90 days"}},"required":["title","goal","success_criteria"]}`)},
	{Name: "update_responsibility", Description: "Edit the goal, criteria or triggers of your own responsibility. Omit unchanged fields.", Schema: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"},` + goalProperties + `},"required":["id"]}`)},
	{Name: "list_responsibilities", Description: "List this agent's open goals.", Schema: json.RawMessage(`{"type":"object","properties":{}}`)},
}

func ResponsibilityRunTools() []ToolSpec {
	return []ToolSpec{
		{Name: "report_run", Description: "End this run. Report total progress and unique owned evidence refs. A completed report needs all evidence and a reached target. Use request_approval for needs_approval.", InputSchema: json.RawMessage(`{"type":"object","properties":{"status":{"enum":["progress","waiting","needs_approval","blocked","completed"]},"summary":{"type":"string"},"progress":` + progressSchema + `,"evidence":{"type":"array","items":{"type":"string"}},"next_action":{"type":"string"},"next_run_in_minutes":{"type":"integer"},"wait_for":{"type":"object","properties":{"event":{"type":"string"},"filter":{"type":"object"}},"required":["event","filter"]},"blocked_reason":{"type":["string","null"]}},"required":["status","summary"]}`)},
		{Name: "request_approval", Description: "End this run with a pending, exact email for the user to approve. Nothing is sent.", InputSchema: json.RawMessage(`{"type":"object","properties":{"action_kind":{"enum":["email_send"]},"payload":` + string(emailSendToolDef.Schema) + `},"required":["action_kind","payload"]}`)},
		{Name: "save_artifact", Description: "Save a distinct evidence item or draft. Start the Markdown body with a heading. Returns an artifact reference.", InputSchema: json.RawMessage(`{"type":"object","properties":{"title":{"type":"string"},"body":{"type":"string"}},"required":["title","body"]}`)},
		{Name: webSearchToolDef.Name, Description: webSearchToolDef.Description, InputSchema: webSearchToolDef.Schema}, {Name: goalTools[2].Name, Description: goalTools[2].Description, InputSchema: goalTools[2].Schema},
	}
}

type goalTurnKey struct{}
type goalTurn struct {
	origin, text string
	notice       bool
}

func (s *Service) responsibilityTool(ctx context.Context, agent string, call Protocol.ToolCall) (string, error) {
	turn, ok := ctx.Value(goalTurnKey{}).(goalTurn)
	if !ok || Shared.IsUnattended(ctx) || s.GoalTool == nil {
		return "", errors.New("only available in an interactive chat turn")
	}
	return s.GoalTool(ctx, agent, turn.origin, turn.text, call.Name, call.Input)
}
