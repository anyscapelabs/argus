package Chat

import (
	"context"

	"github.com/anyscapelabs/argus/Services/Shared"
)

// StartBrowserStream turns on the live view of the tab the agent is driving.
// It is called while the user has the handover card open; frames are emitted as
// events so the webview never has to poll the DevTools socket.
func (s *Service) StartBrowserStream(agentID string) Shared.ActionResult {
	if aerr := s.Core.Ready(); aerr != nil {
		return Shared.ActionResult{Error: aerr}
	}
	if s.Browser == nil {
		return Shared.ActionResult{Error: &Shared.ActionError{
			Code: "browser_unavailable", Message: "this build has no browser support",
		}}
	}
	s.browserMu.Lock()
	defer s.browserMu.Unlock()
	if s.browserStop != nil {
		s.browserStop()
		s.browserStop = nil
	}
	stop, err := s.Browser.Screencast(context.Background(), 1280, 55, func(frame string) {
		s.Core.EmitEvent(Shared.EventBrowserFrame, map[string]any{
			"agent_id": agentID,
			"image":    frame,
		})
	})
	if err != nil {
		return Shared.ActionResult{Error: &Shared.ActionError{Code: "browser_stream", Message: err.Error()}}
	}
	s.browserStop = stop
	s.Core.EmitEvent(Shared.EventBrowserStream, map[string]any{"agent_id": agentID, "active": true})
	return Shared.ActionResult{Ok: true}
}

// StopBrowserStream ends the live view. Calling it when nothing is streaming is
// harmless, which is what lets the card's cleanup run unconditionally.
func (s *Service) StopBrowserStream() Shared.ActionResult {
	s.browserMu.Lock()
	stop := s.browserStop
	s.browserStop = nil
	s.browserMu.Unlock()
	if stop != nil {
		stop()
	}
	s.Core.EmitEvent(Shared.EventBrowserStream, map[string]any{"active": false})
	return Shared.ActionResult{Ok: true}
}
