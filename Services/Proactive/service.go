// Package Proactive is the propose-first queue behind every background
// behaviour: the organizer's file moves, the inbox's archive/trash/label/draft,
// learned routines and smart reminders. Argus never applies one of these on its
// own; the user approves, dismisses or undoes it. Every applied action records
// how to reverse itself.
package Proactive

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/anyscapelabs/argus/Services/Chat"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"github.com/google/uuid"
)

// Applier knows how to perform and reverse one kind of proposal.
type Applier struct {
	Apply func(ctx context.Context, p Storage.ProactiveAction) (undo map[string]any, err error)
	Undo  func(ctx context.Context, p Storage.ProactiveAction) error
}

type Service struct {
	Core *Shared.Core
	Chat *Chat.Service

	mu       sync.RWMutex
	appliers map[string]Applier
}

func New(core *Shared.Core, chat *Chat.Service) *Service {
	return &Service{Core: core, Chat: chat, appliers: map[string]Applier{}}
}

// Register wires one kind. Later registrations replace earlier ones.
func (s *Service) Register(kind string, a Applier) {
	s.mu.Lock()
	s.appliers[kind] = a
	s.mu.Unlock()
}

func (s *Service) applier(kind string) (Applier, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.appliers[kind]
	return a, ok
}

// Propose stores one inert action and shows it as a notice. It returns the
// action ID so a caller can group follow-ups or skip duplicates.
func (s *Service) Propose(ctx context.Context, p Storage.ProactiveAction) (string, error) {
	if s == nil || s.Core == nil || s.Core.DB == nil {
		return "", errors.New("proactive: storage is not ready")
	}
	if strings.TrimSpace(p.AgentID) == "" {
		p.AgentID = "default"
	}
	if strings.TrimSpace(p.Kind) == "" || strings.TrimSpace(p.Title) == "" {
		return "", errors.New("proactive: kind and title are required")
	}
	if len(p.Title) > 160 {
		p.Title = p.Title[:160]
	}
	if len(p.Detail) > 1200 {
		p.Detail = p.Detail[:1200]
	}
	if len(p.PayloadJSON) == 0 {
		p.PayloadJSON = json.RawMessage("{}")
	}
	if len(p.UndoJSON) == 0 {
		p.UndoJSON = json.RawMessage("{}")
	}
	if len(p.EvidenceJSON) == 0 {
		p.EvidenceJSON = json.RawMessage("{}")
	}
	id := "pa_" + uuid.NewString()
	p.ID = id
	p.Status = Storage.ProactiveProposed
	now := nowMs()
	noticeID := "notice_" + uuid.NewString()
	card, _ := json.Marshal(map[string]any{
		"kind": "proactive", "action_id": id, "action_kind": p.Kind,
	})
	text := p.Title
	if strings.TrimSpace(p.Detail) != "" {
		text += " — " + p.Detail
	}
	err := s.Core.DB.WithTx(func(tx *sql.Tx) error {
		if err := Storage.InsertProactive(tx, p); err != nil {
			return err
		}
		return Storage.AppendNotice(tx, p.AgentID, noticeID, text, string(card), now)
	})
	if err != nil {
		return "", err
	}
	s.Core.EmitEvent(Shared.EventProactiveProposed, map[string]any{
		"id": id, "agent_id": p.AgentID, "kind": p.Kind, "title": p.Title,
	})
	s.Core.MessageReceived(p.AgentID, noticeID, Shared.ResponsibilityArrival, false)
	return id, nil
}

func (s *Service) rawList(agentID, status string) ([]Storage.ProactiveAction, error) {
	if s == nil || s.Core == nil || s.Core.DB == nil {
		return nil, errors.New("proactive: storage is not ready")
	}
	if strings.TrimSpace(agentID) == "" {
		agentID = "default"
	}
	return Storage.ListProactive(s.Core.DB.SQL(), agentID, status, 100)
}

// Approve runs the registered applier once and records the undo recipe.
func (s *Service) Approve(ctx context.Context, id string) (Storage.ProactiveAction, error) {
	p, err := Storage.ReadProactive(s.Core.DB.SQL(), id)
	if err != nil {
		return p, err
	}
	if p.Status != Storage.ProactiveProposed {
		return p, fmt.Errorf("proactive: action is already %s", p.Status)
	}
	a, ok := s.applier(p.Kind)
	if !ok || a.Apply == nil {
		return p, fmt.Errorf("proactive: no applier for %s", p.Kind)
	}
	undo, err := a.Apply(ctx, p)
	if err != nil {
		_ = Storage.SetProactiveStatus(s.Core.DB.SQL(), id, Storage.ProactiveFailed, err.Error())
		s.resolved(p, Storage.ProactiveFailed, err.Error())
		return p, err
	}
	if undo != nil {
		if raw, mErr := json.Marshal(undo); mErr == nil {
			p.UndoJSON = raw
			s.setUndo(id, string(raw))
		}
	}
	if err := Storage.SetProactiveStatus(s.Core.DB.SQL(), id, Storage.ProactiveApplied, ""); err != nil {
		return p, err
	}
	p.Status = Storage.ProactiveApplied
	s.resolved(p, Storage.ProactiveApplied, "")
	return p, nil
}

func (s *Service) Dismiss(id string) error {
	p, err := Storage.ReadProactive(s.Core.DB.SQL(), id)
	if err != nil {
		return err
	}
	if err := Storage.SetProactiveStatus(s.Core.DB.SQL(), id, Storage.ProactiveDismissed, ""); err != nil {
		return err
	}
	p.Status = Storage.ProactiveDismissed
	s.resolved(p, Storage.ProactiveDismissed, "")
	return nil
}

func (s *Service) Undo(ctx context.Context, id string) error {
	p, err := Storage.ReadProactive(s.Core.DB.SQL(), id)
	if err != nil {
		return err
	}
	if p.Status != Storage.ProactiveApplied {
		return fmt.Errorf("proactive: action is %s, not applied", p.Status)
	}
	a, ok := s.applier(p.Kind)
	if !ok || a.Undo == nil {
		return fmt.Errorf("proactive: this %s action cannot be undone", p.Kind)
	}
	if err := a.Undo(ctx, p); err != nil {
		return err
	}
	if err := Storage.SetProactiveStatus(s.Core.DB.SQL(), id, Storage.ProactiveUndone, ""); err != nil {
		return err
	}
	p.Status = Storage.ProactiveUndone
	s.resolved(p, Storage.ProactiveUndone, "")
	return nil
}

func (s *Service) setUndo(id, raw string) {
	_, _ = s.Core.DB.SQL().Exec(`UPDATE proactive_actions SET undo_json=?, updated_at=? WHERE id=?`, raw, nowMs(), id)
}

func (s *Service) resolved(p Storage.ProactiveAction, status, msg string) {
	s.Core.EmitEvent(Shared.EventProactiveResolved, map[string]any{
		"id": p.ID, "agent_id": p.AgentID, "kind": p.Kind, "status": status, "error": msg,
	})
}

// Decide runs the small model over a bounded prompt and returns its trimmed
// answer. It is used only for classification and extraction; callers must
// always have a deterministic fallback so a model/network failure degrades
// instead of blocking.
func (s *Service) Decide(ctx context.Context, system, prompt string, maxTokens int) (string, error) {
	if s == nil || s.Chat == nil {
		return "", errors.New("proactive: no model is available")
	}
	return s.Chat.Complete(ctx, system, prompt, maxTokens)
}

// bounded keeps a model answer to one short line.
func bounded(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n]
	}
	return s
}

// noticeText is the compact sentence a card shows; kept here so every producer
// phrases a proposal the same way.
func noticeText(title, detail string) string {
	if strings.TrimSpace(detail) == "" {
		return title
	}
	return title + " — " + detail
}

func nowMs() int64 { return time.Now().UnixMilli() }

var _ = bounded
var _ = noticeText
