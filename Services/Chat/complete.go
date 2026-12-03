package Chat

import (
	"context"
	"errors"
	"strings"

	"github.com/anyscapelabs/argus/Protocol"
	"github.com/anyscapelabs/argus/Router"
	"github.com/anyscapelabs/argus/Services/Shared"
)

// Complete is a single, tool-free text generation used by background services
// (classification, commitment extraction, routine naming). It resolves the same
// provider and key as a normal turn, prefers the cheap slot when one is set, and
// never writes a message row or emits a chat event. Callers must treat the
// prompt as data: no conversation is implied.
func (s *Service) Complete(ctx context.Context, system, prompt string, maxTokens int) (string, error) {
	if s == nil || s.Core == nil {
		return "", errors.New("chat is not available")
	}
	ref := Shared.RouterAutoModelRef
	if slots, err := s.Core.DB.ListModelSlots(); err == nil {
		for _, slot := range slots {
			if slot.Slot == Shared.SlotCheap && strings.TrimSpace(slot.Ref) != "" {
				ref = slot.Ref
				break
			}
		}
	}
	if maxTokens <= 0 {
		maxTokens = 512
	}
	req := Protocol.Request{
		Messages: []Protocol.Message{{
			Role:   Protocol.RoleUser,
			Blocks: []Protocol.Block{{Type: Protocol.BlockText, Text: prompt}},
		}},
		System:          system,
		MaxOutputTokens: int64(maxTokens),
	}
	target, modelID, err := s.resolveLoopTarget(ref)
	if err != nil {
		return "", err
	}
	req.Model = modelID
	res := Protocol.Collect(Router.New().Run(ctx, &req, &target, &Router.Trace{}))
	if res.Error != nil {
		return "", errors.New("model request failed: " + res.Error.Code)
	}
	var b strings.Builder
	for _, block := range res.Message.Blocks {
		if block.Type == Protocol.BlockText {
			b.WriteString(block.Text)
		}
	}
	return strings.TrimSpace(b.String()), nil
}
