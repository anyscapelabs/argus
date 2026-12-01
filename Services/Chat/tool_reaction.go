package Chat

import (
	"context"
	"encoding/json"

	"github.com/anyscapelabs/argus/Protocol"
	"github.com/anyscapelabs/argus/Services/Shared"
)

func runReactToMessageTool(
	s *Service,
	ctx context.Context,
	_ string,
	agentID, _ string,
	call Protocol.ToolCall,
	result resultFn,
	activity activityFn,
) Protocol.Block {
	activity("reaction", "")
	var input struct {
		Emoji string `json:"emoji"`
	}
	if err := json.Unmarshal([]byte(call.Input), &input); err != nil {
		return result("invalid reaction arguments", true)
	}
	messageID := Shared.ReactionTarget(ctx)
	if messageID == "" {
		return result("no user message to react to", true)
	}
	if aerr := s.setUserMessageReaction(agentID, messageID, input.Emoji); aerr != nil {
		return result(aerr.Error(), true)
	}
	return result("Reaction saved.", false)
}
