package Chat

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/anyscapelabs/argus/Keyring"
	"github.com/anyscapelabs/argus/Models"
	"github.com/anyscapelabs/argus/Protocol"
	"github.com/anyscapelabs/argus/Router"
	"github.com/anyscapelabs/argus/Services/Shared"
)

// DesktopModelTurn builds a ModelTurn over the desktop Router/Protocol stack:
// the same provider resolution, keyring key, quirks and adapter family the
// interactive send path uses. Silent runs (responsibility worker) call
// RunAgentLoop with this turn; it writes no messages rows and emits no
// chat:* events.
//
// modelRef empty uses Shared.RouterAutoModelRef. The turn resolves the
// provider fresh each call so a key entered mid-run is picked up.
func DesktopModelTurn(s *Service, modelRef string) ModelTurn {
	if strings.TrimSpace(modelRef) == "" {
		modelRef = Shared.RouterAutoModelRef
	}
	return func(ctx context.Context, cfg LoopConfig, messages []LoopMessage) (ModelResponse, error) {
		ref := modelRef
		if ref == Shared.RouterAutoModelRef && !cfg.ExactModel {
			if profile, ok, err := s.Core.DB.GetAgentProfile(cfg.AgentID); err == nil && ok && profile.ModelRef != "" {
				ref = profile.ModelRef
			} else if slots, err := s.Core.DB.ListModelSlots(); err == nil {
				for _, slot := range slots {
					if slot.Slot == Shared.SlotCheap && slot.Ref != "" {
						ref = slot.Ref
						break
					}
				}
			}
		}
		req := Protocol.Request{
			Messages:        loopMessagesToProtocol(messages),
			System:          cfg.System,
			MaxOutputTokens: defaultMaxOutputTokens,
			Tools:           toolSpecsToProtocol(cfg.Tools),
			ToolChoice:      Protocol.ToolChoice{Mode: Protocol.ToolChoiceAuto},
		}
		if cfg.MaxOutputTokens > 0 {
			req.MaxOutputTokens = min(req.MaxOutputTokens, cfg.MaxOutputTokens)
		}
		if cfg.MaxInputBytes > 0 {
			b, err := json.Marshal(req)
			if err != nil || len(b)+256 > cfg.MaxInputBytes {
				return ModelResponse{}, ErrTurnBudget
			}
		}
		target, modelID, err := s.resolveLoopTarget(ref)
		if err != nil {
			return ModelResponse{}, err
		}
		req.Model = modelID
		providerID, _ := Models.SplitRef(ref)
		clampToModel(s, ref, providerID, modelID, &target, &req.MaxOutputTokens)
		price := s.modelPrice(ref)
		var reserved float64
		if cfg.RemainingUSD != nil {
			if price == nil || price.Input == nil || price.Output == nil {
				provider, _ := s.Core.Store.Get().Provider(providerID)
				pc, _, _ := s.Core.DB.GetProviderConfig(providerID)
				if live := s.Core.FetchLive(ctx, provider, target.ExtraHeaders, pc, false); live != nil && !live.Stale {
					price = live.ByID[strings.ToLower(modelID)].Cost
				}
			}
			if price == nil || price.Input == nil || price.Output == nil {
				return ModelResponse{}, ErrUnpricedModel
			}
			reserved, err = boundRequest(&req, price, cfg.RemainingUSD())
			if err != nil {
				return ModelResponse{}, err
			}
		}

		res := Protocol.Collect(Router.New().Run(ctx, &req, &target, &Router.Trace{}))
		if res.Error != nil {
			return ModelResponse{CostUSD: reserved}, errors.New("model request failed: " + res.Error.Code)
		}
		out := ModelResponse{}
		for _, b := range res.Message.Blocks {
			if b.Type == Protocol.BlockText {
				out.Text += b.Text
			}
		}
		for _, b := range res.Message.Blocks {
			if b.Type == Protocol.BlockToolUse && b.ToolCall != nil && b.ToolCall.Valid && b.ToolCall.Name != "" {
				out.ToolCalls = append(out.ToolCalls, ToolCall{ID: b.ToolCall.ID, Name: b.ToolCall.Name, Args: b.ToolCall.Input})
			}
		}
		out.InputTokens = int(res.Usage.InputTokens)
		out.OutputTokens = int(res.Usage.OutputTokens)
		out.CostUSD = reserved
		if cost := computeCostFromPrice(res.Usage, price); cost != nil && res.Usage.InputTokens > 0 && res.Usage.OutputTokens > 0 {
			out.CostUSD = *cost
		}
		return out, nil
	}
}

func (s *Service) resolveLoopTarget(modelRef string) (Protocol.Target, string, error) {
	providerID, modelID := Models.SplitRef(modelRef)
	if providerID == Shared.RouterProviderID && !s.allowedModel(modelID) {
		return Protocol.Target{}, "", errors.New("model is not in the paired plan")
	}
	provider, ok := s.Core.Store.Get().Provider(providerID)
	if !ok {
		return Protocol.Target{}, "", errors.New("unknown provider " + providerID)
	}
	if base := s.baseURLOverride(providerID); base != "" {
		provider.BaseURL = base
	}
	key := ""
	if !provider.NoAuth {
		stored, err := Keyring.GetFor(providerID)
		if err != nil {
			if errors.Is(err, Keyring.ErrNotFound) {
				return Protocol.Target{}, "", errors.New("connect " + providerID + " before sending")
			}
			return Protocol.Target{}, "", errors.New("the secrets store is unreachable")
		}
		key = stored
	}
	overlayProvider, _ := s.Core.Overlay.Lookup(providerID)
	target, err := Router.TargetFor(provider, modelID, key, Router.TargetOptions{
		ExtraHeaders: overlayProvider.ExtraHeaders,
		Quirks:       overlayProvider.Quirks,
	})
	if err != nil {
		return Protocol.Target{}, "", err
	}
	return target, modelID, nil
}

func toolSpecsToProtocol(tools []ToolSpec) []Protocol.ToolDef {
	out := make([]Protocol.ToolDef, 0, len(tools))
	for _, t := range tools {
		out = append(out, Protocol.ToolDef{Name: t.Name, Description: t.Description, Schema: t.InputSchema})
	}
	return out
}

var ErrTurnBudget = errors.New("cannot price this model turn within the remaining budget")
var ErrUnpricedModel = errors.New("model has no input/output prices")

// Use bytes, not the average four characters/token estimate, to bound text
// input. Include framing and tool schemas and charge reasoning conservatively.
func boundRequest(req *Protocol.Request, p *Models.Cost, left float64) (float64, error) {
	if p == nil || p.Input == nil || p.Output == nil || left <= 0 {
		return 0, ErrTurnBudget
	}
	raw, err := json.Marshal(req)
	if err != nil {
		return 0, err
	}
	in, out := *p.Input, *p.Output
	for _, rate := range []*float64{p.CacheRead, p.CacheWrite} {
		if rate != nil {
			in = max(in, *rate)
		}
	}
	if p.Reasoning != nil {
		out += *p.Reasoning
	} else {
		out *= 2
	}
	if in < 0 || out < 0 || math.IsNaN(in+out+left) || math.IsInf(in+out+left, 0) {
		return 0, ErrTurnBudget
	}
	input := float64(len(raw)+256+16*(len(req.Messages)+len(req.Tools))) * in / 1e6
	if input >= left {
		return 0, ErrTurnBudget
	}
	if out > 0 {
		req.MaxOutputTokens = min(req.MaxOutputTokens, int64(math.Floor((left-input)*1e6/out)))
	}
	if req.MaxOutputTokens < 1 {
		return 0, ErrTurnBudget
	}
	return input + float64(req.MaxOutputTokens)*out/1e6, nil
}

// Reserve the same slot used by send; a busy check alone races a live send.
func ReserveSilent(s *Service, agent, id string) (release func(), ok bool) {
	id = "silent:" + id
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, busy := s.agentRun[agent]; busy {
		return nil, false
	}
	if s.agentRun == nil {
		s.agentRun = map[string]string{}
	}
	s.agentRun[agent] = id
	return func() {
		s.mu.Lock()
		if s.agentRun[agent] == id {
			delete(s.agentRun, agent)
		}
		s.mu.Unlock()
		s.WakeAgent(agent)
	}, true
}

// loopMessagesToProtocol converts the generic loop messages to Protocol
// messages, restoring tool_use/tool_result pairing.
func loopMessagesToProtocol(msgs []LoopMessage) []Protocol.Message {
	var out []Protocol.Message
	var pendingToolResults []Protocol.Block
	flushToolResults := func() {
		if len(pendingToolResults) > 0 {
			out = append(out, Protocol.Message{Role: Protocol.RoleUser, Blocks: pendingToolResults})
			pendingToolResults = nil
		}
	}
	for _, m := range msgs {
		switch m.Role {
		case "assistant":
			flushToolResults()
			blocks := []Protocol.Block{}
			if strings.TrimSpace(m.Content) != "" {
				blocks = append(blocks, Protocol.Block{Type: Protocol.BlockText, Text: m.Content})
			}
			for _, c := range m.ToolCalls {
				blocks = append(blocks, Protocol.Block{Type: Protocol.BlockToolUse, ToolCall: &Protocol.ToolCall{ID: c.ID, Name: c.Name, Input: c.Args, Valid: true}})
			}
			if len(blocks) == 0 {
				blocks = []Protocol.Block{{Type: Protocol.BlockText, Text: ""}}
			}
			out = append(out, Protocol.Message{Role: Protocol.RoleAssistant, Blocks: blocks})
		case "tool":
			pendingToolResults = append(pendingToolResults, Protocol.Block{Type: Protocol.BlockToolResult, ToolRefID: m.ToolCallID, ToolName: m.ToolName, Text: m.Content})
		default: // user
			flushToolResults()
			text := m.Content
			out = append(out, Protocol.Message{Role: Protocol.RoleUser, Blocks: []Protocol.Block{{Type: Protocol.BlockText, Text: text}}})
		}
	}
	flushToolResults()
	return out
}
