package uibridge

import (
	"sync"

	"argus-code/internal/permissions"
	"argus-code/internal/tools"
)

type UI struct {
	bridge *Bridge
	turnID string
	mu     sync.Mutex
}

func NewUI(b *Bridge) *UI { return &UI{bridge: b} }

func (u *UI) SetTurn(id string) {
	u.mu.Lock()
	u.turnID = id
	u.mu.Unlock()
}

func (u *UI) turn() string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.turnID
}

func (u *UI) Thinking(s string) {
	u.bridge.emit("assistant.thinking", ThinkingData{TurnID: u.turn(), Text: s})
}

func (u *UI) StreamText(s string) {
	u.bridge.emit("assistant.delta", AssistantDeltaData{TurnID: u.turn(), Text: s})
}

func (u *UI) ToolStart(name, input string) {
	u.bridge.emitToolStart(u.turn(), name, input)
}

func (u *UI) ToolResult(name string, res tools.Result) {
	u.bridge.emitToolResult(u.turn(), name, res)
}

func (u *UI) Notice(s string) {
	u.bridge.emit("notice", NoticeData{TurnID: u.turn(), Text: s})
}

func (u *UI) AskPermission(a permissions.Action) permissions.Decision {
	return u.bridge.requestPermission(u.turn(), a)
}
