package Responsibility

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anyscapelabs/argus/Services/Chat"
	"github.com/anyscapelabs/argus/Services/MCP"
	"github.com/anyscapelabs/argus/Services/Scheduler/wake"
	"github.com/anyscapelabs/argus/Services/Shared"
	"github.com/anyscapelabs/argus/Storage"
	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type flight struct {
	agent, id string
	cancel    context.CancelFunc
}
type Service struct {
	core                              *Shared.Core
	chat                              *Chat.Service
	turn                              Chat.ModelTurn
	now                               func() time.Time
	online                            *wake.Online
	poke                              *wake.Poke
	ctx                               context.Context
	stop                              context.CancelFunc
	wg                                sync.WaitGroup
	tenant                            sync.RWMutex
	draining                          atomic.Bool
	mu                                sync.Mutex
	running                           map[string]flight
	lastPrune, lastPoll, lastComposio time.Time
	mailClient                        func(context.Context, string) (*http.Client, error)
	composio                          func() *MCP.Composio
	sendEmail                         func(context.Context, Storage.Action, Chat.ApprovalEmail) error
}

func New(core *Shared.Core, chat *Chat.Service) *Service {
	s := &Service{core: core, chat: chat, now: time.Now, poke: wake.NewPoke(), online: wake.NewOnline(), running: map[string]flight{}}
	s.ctx, s.stop = context.WithCancel(context.Background())
	if chat != nil {
		s.turn = Chat.DesktopModelTurn(chat, "")
		s.sendEmail = func(ctx context.Context, a Storage.Action, p Chat.ApprovalEmail) error {
			return Chat.SendApprovedEmail(ctx, chat, a, p)
		}
	}
	return s
}
func (s *Service) db() *Storage.DB { return s.core.DB }
func (s *Service) enabled() bool {
	return s.db() != nil
}
func jsonText(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}
func id(prefix string) string { return prefix + uuid.NewString() }

var errDisabled = errors.New("responsibilities are disabled")

func (s *Service) enter() (func(), error) {
	s.tenant.RLock()
	if s.draining.Load() || s.ctx.Err() != nil || !s.enabled() {
		s.tenant.RUnlock()
		return nil, errDisabled
	}
	return s.tenant.RUnlock, nil
}
func (s *Service) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	if err := s.core.Bootstrap(ctx); err != nil {
		return err
	}
	if err := s.recover(); err != nil {
		return err
	}
	s.core.OnEvent(s.onEvent)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for s.ctx.Err() == nil {
			delay, err := s.sweep()
			if err != nil {
				log.Printf("responsibility sweep: %v", err)
				delay = wake.MaxSleep
			}
			s.poke.Sleep(s.ctx, delay)
		}
	}()
	return nil
}
func (s *Service) ServiceShutdown() error { s.stop(); s.cancelFlights(""); s.wg.Wait(); return nil }
func (s *Service) cancelFlights(rid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, f := range s.running {
		if rid == "" || k == rid {
			f.cancel()
		}
	}
}
func (s *Service) publish(r Storage.Responsibility, d *delivery) {
	s.core.EmitEvent(Shared.EventResponsibilityUpdated, map[string]any{"id": r.ID, "agent_id": r.AgentID, "status": r.Status, "progress": r.Progress})
	if d != nil {
		s.deliver(r.AgentID, *d)
	}
	s.poke.Poke()
}

// FenceTenant runs before the tenant purge. New and late writers cannot race
// the deletion; the returned release is called after switching the identity.
func FenceTenant(s *Service) func() {
	s.draining.Store(true)
	s.cancelFlights("")
	s.tenant.Lock()
	return func() { s.draining.Store(false); s.tenant.Unlock(); s.poke.Poke() }
}
func RemoveAgent(s *Service, agent string) error {
	s.tenant.RLock()
	defer s.tenant.RUnlock()
	rows, err := Storage.RespList(s.db().SQL(), agent, "open")
	if err != nil {
		return err
	}
	for _, r := range rows {
		if err = s.cancel(r.ID, "agent removed"); err != nil {
			return err
		}
	}
	return nil
}

// Recover in-flight approvals from the existing ledger. Never retry a send
// after an ambiguous crash; a missing receipt can only mean unconfirmed.
func (s *Service) recover() error {
	_, err := s.db().SQL().Exec(`UPDATE responsibility_runs SET ended_at=?,stop_reason='abandoned',error='App stopped before the run finished' WHERE ended_at IS NULL`, s.now().UnixMilli())
	if err != nil {
		return err
	}
	ids, err := Storage.RespIDs(s.db().SQL(), `SELECT id FROM responsibility_approvals WHERE status='approved' AND settled_at IS NULL`)
	if err != nil {
		return err
	}
	for _, aid := range ids {
		if err = s.settleSend(aid); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}
