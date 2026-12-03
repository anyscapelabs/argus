package Chat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/anyscapelabs/argus/Protocol"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"github.com/google/uuid"
)

// Reflect is the success side of the learning loop. The failure side is
// automatic (Learning.RecordOutcome); a win only becomes reusable knowledge
// when the agent names the pattern, so this tool is cheap, explicit and
// limited to the agent that earned it.
func runReflectTool(
	s *Service,
	ctx context.Context,
	runID, agentID string,
	_ string,
	call Protocol.ToolCall,
	result resultFn,
	activity activityFn,
) Protocol.Block {
	var input struct {
		Situation string `json:"situation"`
		Approach  string `json:"approach"`
		Outcome   string `json:"outcome"`
		Rule      string `json:"rule"`
	}
	if err := json.Unmarshal([]byte(call.Input), &input); err != nil {
		return result("invalid tool input: could not parse the reflect arguments", true)
	}
	if Shared.IsUnattended(ctx) {
		return result("reflection is only available in an interactive run", true)
	}
	input.Situation = strings.Join(strings.Fields(input.Situation), " ")
	input.Approach = strings.Join(strings.Fields(input.Approach), " ")
	input.Outcome = strings.Join(strings.Fields(input.Outcome), " ")
	input.Rule = strings.Join(strings.Fields(input.Rule), " ")
	for name, value := range map[string]string{
		"situation": input.Situation, "approach": input.Approach,
		"outcome": input.Outcome, "rule": input.Rule,
	} {
		if value == "" {
			return result("reflect needs a non-empty "+name, true)
		}
		if len(value) > 600 {
			return result(name+" is too long (max 600 characters)", true)
		}
	}
	key := "playbook:" + strings.ToLower(strings.ReplaceAll(input.Rule, " ", "_"))
	if len(key) > 60 {
		key = key[:60]
	}
	activity("tool_started", key)
	value := fmt.Sprintf("When %s → %s. Outcome: %s. Rule: %s",
		input.Situation, input.Approach, input.Outcome, input.Rule)
	id, _ := uuid.NewV7()
	_, err := s.Core.DB.UpsertMemory(Storage.Memory{
		ID: id.String(), AgentID: agentID, Key: key, Value: value,
		Scope: "contextual", Confidence: 0.9, SourceType: "run_reflection",
		SourceRunID: runID,
	})
	activity("tool_finished", key)
	if err != nil {
		return result("could not save the reflection: "+err.Error(), true)
	}
	return result("Saved a reusable playbook note. It will surface when a similar task comes up.", false)
}
