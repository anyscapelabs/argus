package Chat

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/anyscapelabs/argus/Services/Shared"
)

func cleanReaction(reaction string) (string, *Shared.ActionError) {
	reaction = strings.TrimSpace(reaction)
	if reaction == "" {
		return "", Shared.NewError(Shared.CodeBadInput, "Reaction is required")
	}
	if utf8.RuneCountInString(reaction) > 16 {
		return "", Shared.NewError(Shared.CodeBadInput, "Reaction is too long")
	}
	for _, r := range reaction {
		if unicode.IsControl(r) || r == '\n' || r == '\r' {
			return "", Shared.NewError(Shared.CodeBadInput, "Reaction contains invalid characters")
		}
	}
	return reaction, nil
}

func (s *Service) saveReaction(agentID, messageID, reaction string) (string, *Shared.ActionError) {
	clean, aerr := cleanReaction(reaction)
	if aerr != nil {
		return "", aerr
	}
	if err := s.Core.DB.SetMessageReaction(messageID, clean, reactionSignal(clean)); err != nil {
		return "", Shared.NewError(Shared.CodeStorage, err.Error())
	}
	s.Core.EmitEvent(Shared.EventChatMessage, map[string]any{
		"agent_id": agentID, "message_id": messageID, "reaction": clean,
	})
	return clean, nil
}

func (s *Service) SetMessageReaction(agentID, messageID, reaction string) Shared.MessageReactionResult {
	if aerr := s.Core.Ready(); aerr != nil {
		return Shared.MessageReactionResult{Error: aerr}
	}
	agentID = normalizeAgentID(agentID)
	message, found, err := s.Core.DB.GetMessage(strings.TrimSpace(messageID))
	if err != nil {
		return Shared.MessageReactionResult{Error: Shared.NewError(Shared.CodeStorage, err.Error())}
	}
	if !found || message.AgentID != agentID {
		return Shared.MessageReactionResult{Error: Shared.NewError(Shared.CodeNotFound, "That message was not found")}
	}
	if message.Role != "assistant" || message.Kind != "" || message.Status == "streaming" || (strings.TrimSpace(message.Text) == "" && strings.TrimSpace(message.ErrorMessage) == "") {
		return Shared.MessageReactionResult{Error: Shared.NewError(Shared.CodeBadInput, "Only completed assistant messages can be reacted to")}
	}
	if strings.TrimSpace(reaction) == "" {
		if err := s.Core.DB.SetMessageReaction(message.ID, "", 0); err != nil {
			return Shared.MessageReactionResult{Error: Shared.NewError(Shared.CodeStorage, err.Error())}
		}
		s.Core.EmitEvent(Shared.EventChatMessage, map[string]any{"agent_id": agentID, "message_id": message.ID})
		return Shared.MessageReactionResult{Ok: true, MessageID: message.ID}
	}
	clean, aerr := s.saveReaction(agentID, message.ID, reaction)
	if aerr != nil {
		return Shared.MessageReactionResult{Error: aerr}
	}
	return Shared.MessageReactionResult{Ok: true, MessageID: message.ID, Reaction: clean}
}

// setUserMessageReaction is the agent-side counterpart of SetMessageReaction.
// It is deliberately internal: only the current turn's direct human message can
// be acknowledged, never a steering row or a message in another agent's chat.
func (s *Service) setUserMessageReaction(agentID, messageID, reaction string) *Shared.ActionError {
	if aerr := s.Core.Ready(); aerr != nil {
		return aerr
	}
	agentID = normalizeAgentID(agentID)
	message, found, err := s.Core.DB.GetMessage(strings.TrimSpace(messageID))
	if err != nil {
		return Shared.NewError(Shared.CodeStorage, err.Error())
	}
	if !found || message.AgentID != agentID || message.Role != "user" || message.Kind != "" || message.Status == "cancelled" {
		return Shared.NewError(Shared.CodeBadInput, "That message cannot be reacted to")
	}
	_, aerr := s.saveReaction(agentID, message.ID, reaction)
	return aerr
}

func reactionSignal(reaction string) int {
	normalized := strings.ReplaceAll(reaction, "\ufe0f", "")
	switch normalized {
	case "👍", "👍🏻", "👍🏼", "👍🏽", "👍🏾", "👍🏿":
		return 1
	case "👎", "👎🏻", "👎🏼", "👎🏽", "👎🏾", "👎🏿":
		return -1
	default:
		return 0
	}
}
