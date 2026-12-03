package Proactive

import (
	"context"
	"time"

	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
)

// List returns the propose-first queue for an agent, newest first.
func (s *Service) List(agentID, status string) Shared.ProactiveListResult {
	if s == nil || s.Core == nil || s.Core.DB == nil {
		return Shared.ProactiveListResult{Error: Shared.NewError(Shared.CodeNotConfigured, "The agent is still starting")}
	}
	rows, err := s.listViews(agentID, status)
	if err != nil {
		return Shared.ProactiveListResult{Error: Shared.NewError(Shared.CodeStorage, err.Error())}
	}
	return Shared.ProactiveListResult{Actions: rows}
}

func (s *Service) listViews(agentID, status string) ([]Shared.ProactiveView, error) {
	actions, err := Storage.ListProactive(s.Core.DB.SQL(), agentID, status, 100)
	if err != nil {
		return nil, err
	}
	out := make([]Shared.ProactiveView, 0, len(actions))
	for _, a := range actions {
		out = append(out, Shared.ProactiveView{
			ID: a.ID, AgentID: a.AgentID, Kind: a.Kind, Title: a.Title, Detail: a.Detail,
			Status: a.Status, Confidence: a.Confidence, CreatedAt: a.CreatedAt,
		})
	}
	return out, nil
}

// Approve applies one proposal. The context is bounded so a slow provider
// cannot hold the UI call open forever.
func (s *Service) ApproveAction(id string) Shared.ActionResult {
	if s == nil || s.Core == nil || s.Core.DB == nil {
		return Shared.ActionResult{Error: Shared.NewError(Shared.CodeNotConfigured, "The agent is still starting")}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := s.Approve(ctx, id); err != nil {
		return Shared.ActionResult{Error: Shared.NewError(Shared.CodeProviderError, err.Error())}
	}
	return Shared.ActionResult{Ok: true}
}

func (s *Service) DismissAction(id string) Shared.ActionResult {
	if s == nil || s.Core == nil || s.Core.DB == nil {
		return Shared.ActionResult{Error: Shared.NewError(Shared.CodeNotConfigured, "The agent is still starting")}
	}
	if err := s.Dismiss(id); err != nil {
		return Shared.ActionResult{Error: Shared.NewError(Shared.CodeStorage, err.Error())}
	}
	return Shared.ActionResult{Ok: true}
}

func (s *Service) UndoAction(id string) Shared.ActionResult {
	if s == nil || s.Core == nil || s.Core.DB == nil {
		return Shared.ActionResult{Error: Shared.NewError(Shared.CodeNotConfigured, "The agent is still starting")}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := s.Undo(ctx, id); err != nil {
		return Shared.ActionResult{Error: Shared.NewError(Shared.CodeProviderError, err.Error())}
	}
	return Shared.ActionResult{Ok: true}
}
