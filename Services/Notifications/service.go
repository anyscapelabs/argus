// Package Notifications delivers native previews of committed agent messages.
package Notifications

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type Alert struct {
	ID, Title, Body string
	Silent          bool
}
type Native interface {
	Authorize() error
	Send(Alert) error
}
type Destination struct {
	AgentID   string `json:"agent_id"`
	MessageID string `json:"message_id"`
	Seq       int    `json:"seq"`
}
type Service struct {
	core             *Shared.Core
	native           Native
	focused          func() bool
	mu               sync.Mutex
	viewing, pending string
	recent           []string
}

func New(core *Shared.Core, native Native, focused func() bool) *Service {
	s := &Service{core: core, native: native, focused: focused}
	core.OnEvent(func(name string, data any) {
		if name != Shared.EventChatMessage {
			return
		}
		if m, ok := data.(Shared.ReceivedMessage); ok && m.Received && !m.Quiet {
			if err := s.deliver(m); err != nil {
				log.Printf("notifications: %v", err)
			}
		}
	})
	return s
}
func (s *Service) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if err := s.core.Bootstrap(ctx); err != nil {
		return err
	}
	if s.native != nil {
		if err := s.native.Authorize(); err != nil {
			log.Printf("notifications: authorization unavailable: %v", err)
		}
	}
	return nil
}

// Viewing is the conversation displayed by the webview, or "" on another page.
// A hidden/minimized/unfocused window is never treated as reading a message.
func (s *Service) Viewing(agentID string) { s.mu.Lock(); s.viewing = agentID; s.mu.Unlock() }

func FenceTenant(s *Service) func() {
	s.mu.Lock()
	s.viewing = ""
	s.pending = ""
	s.recent = nil
	s.mu.Unlock()
	return func() {}
}

func preview(text string) string {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	const limit = 240
	r := []rune(text)
	if len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return text
}

func (s *Service) deliver(m Shared.ReceivedMessage) error {
	if m.Quiet || !m.Received || s.native == nil || s.core.DB == nil {
		return nil
	}
	s.mu.Lock()
	reading := s.viewing == m.AgentID
	s.mu.Unlock()
	if reading && s.focused != nil && s.focused() {
		return nil
	}
	var title, body, prefs, mutes string
	e := s.core.DB.SQL().QueryRow(`SELECT coalesce(nullif(trim(p.agent_name),''),nullif(trim(p.handle),''),'Argus'),m.text,
	 coalesce((SELECT value FROM app_settings WHERE key='argus-notifications'),'{}'),coalesce((SELECT value FROM app_settings WHERE key='muted_agent_ids'),'[]')
	 FROM messages m JOIN agent_profiles p ON p.id=m.agent_id WHERE m.id=? AND m.agent_id=? AND m.role='assistant' AND m.status='complete' AND m.kind IN ('',?) AND EXISTS(SELECT 1 FROM account_entitlements)`, m.MessageID, m.AgentID, Storage.MessageKindResponsibilityNotice).Scan(&title, &body, &prefs, &mutes)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	settings := struct{ Desktop, AgentMessages, TaskComplete, Sounds bool }{true, true, true, false}
	var muted []string
	if err := json.Unmarshal([]byte(prefs), &settings); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(mutes), &muted); err != nil {
		return err
	}
	if !settings.Desktop || slices.Contains(muted, m.AgentID) {
		return nil
	}
	switch m.Category {
	case Shared.TaskArrival:
		if !settings.TaskComplete {
			return nil
		}
	case Shared.ReplyArrival, Shared.ResponsibilityArrival, Shared.BriefingArrival:
		if !settings.AgentMessages {
			return nil
		}
	default:
		return nil
	}
	body = preview(body)
	if body == "" {
		return nil
	}
	s.mu.Lock()
	if slices.Contains(s.recent, m.MessageID) {
		s.mu.Unlock()
		return nil
	}
	s.recent = append(s.recent, m.MessageID)
	if len(s.recent) > 256 {
		s.recent = s.recent[1:]
	}
	s.mu.Unlock()
	if err := s.native.Send(Alert{ID: m.MessageID, Title: title, Body: body, Silent: !settings.Sounds}); err != nil {
		return err
	}
	return nil
}

// Called by the native activation callback. The renderer might not have mounted
// yet; keep the ID until it subscribes. Never trust text from an OS payload.
func Open(s *Service, id string) {
	if id == "" {
		return
	}
	s.mu.Lock()
	s.pending = id
	s.mu.Unlock()
	s.core.EmitEvent(Shared.EventNotificationOpen, nil)
}
func (s *Service) TakeOpen() (*Destination, error) {
	s.mu.Lock()
	id := s.pending
	s.pending = ""
	s.mu.Unlock()
	if id == "" || s.core.DB == nil {
		return nil, nil
	}
	var d Destination
	err := s.core.DB.SQL().QueryRow(`SELECT m.agent_id,m.id,m.seq FROM messages m JOIN agent_profiles p ON p.id=m.agent_id WHERE m.id=? AND m.role='assistant' AND m.status='complete' AND m.kind IN ('',?) AND EXISTS(SELECT 1 FROM account_entitlements)`, id, Storage.MessageKindResponsibilityNotice).Scan(&d.AgentID, &d.MessageID, &d.Seq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}
