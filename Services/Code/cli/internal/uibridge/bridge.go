package uibridge

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"

	"argus-code/internal/app"
	"argus-code/internal/modes"
	"argus-code/internal/permissions"
	"argus-code/internal/subagent"
	"argus-code/internal/tools"
	"argus-code/internal/update"
)

type Bridge struct {
	app *app.App
	in  io.Reader
	out io.Writer

	writeMu sync.Mutex
	turnSeq atomic.Int64
	toolSeq atomic.Int64
	reqSeq  atomic.Int64

	permMu     sync.Mutex
	permWait   map[string]chan permissions.Decision
	lastToolID string

	runMu  sync.Mutex
	cancel context.CancelFunc
	busy   bool

	ui *UI
}

func New(a *app.App, in io.Reader, out io.Writer) *Bridge {
	if in == nil {
		in = os.Stdin
	}
	if out == nil {
		out = os.Stdout
	}
	b := &Bridge{app: a, in: in, out: out, permWait: map[string]chan permissions.Decision{}}
	b.ui = NewUI(b)
	a.SetUI(b.ui)
	return b
}

func (b *Bridge) Run(ctx context.Context) error {
	b.emitHello()
	b.emitState()
	go b.watchUpdates(ctx)

	scanner := bufio.NewScanner(b.in)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var env Envelope
		if err := json.Unmarshal([]byte(line), &env); err != nil {
			b.emitError(env.ID, "invalid json: "+err.Error())
			continue
		}
		if env.Type == "quit" {
			b.cancelCurrent()
			b.reply(env.ID, "quit.ok", map[string]any{"ok": true})
			return nil
		}
		b.handle(ctx, env)
	}
	b.cancelCurrent()
	if err := scanner.Err(); err != nil {
		return err
	}
	return nil
}

func (b *Bridge) handle(ctx context.Context, env Envelope) {
	switch env.Type {
	case "hello":
		b.reply(env.ID, "hello.ok", map[string]any{"protocol_version": ProtocolVersion})
		b.emitState()
		if b.app.Session != nil {
			b.emit("session.history", b.sessionHistory())
		}
	case "state.get":
		b.reply(env.ID, "state", b.state())
	case "submit":
		var d SubmitData
		if err := json.Unmarshal(env.Data, &d); err != nil {
			b.emitError(env.ID, err.Error())
			return
		}
		turnID := b.startTurn(strings.TrimSpace(d.Text))
		b.reply(env.ID, "submit.ok", map[string]any{"turn_id": turnID})
	case "cancel":
		b.cancelCurrent()
		b.reply(env.ID, "cancel.ok", map[string]any{"ok": true})
	case "mode.set":
		var d SetModeData
		_ = json.Unmarshal(env.Data, &d)
		b.app.SetMode(modes.Parse(d.Mode))
		b.emitState()
		b.reply(env.ID, "mode.ok", map[string]any{"mode": b.app.CurrentMode().String()})
	case "model.set":
		var d SetModelData
		_ = json.Unmarshal(env.Data, &d)
		if err := b.app.SetModel(strings.TrimSpace(d.Model)); err != nil {
			b.emitError(env.ID, err.Error())
			return
		}
		b.emitState()
		b.reply(env.ID, "model.ok", map[string]any{"model": b.app.CurrentModel()})
	case "models.list":
		items, err := b.app.ListModels(ctx)
		if err != nil {
			b.emitError(env.ID, err.Error())
			return
		}
		b.reply(env.ID, "models", ModelsData{Items: items})
		b.emit("models", ModelsData{Items: items})
	case "sessions.list":
		items, err := b.app.ListSessions(ctx)
		if err != nil {
			b.emitError(env.ID, err.Error())
			return
		}
		b.reply(env.ID, "sessions", SessionsData{Items: items})
		b.emit("sessions", SessionsData{Items: items})
	case "session.resume":
		var d ResumeSessionData
		_ = json.Unmarshal(env.Data, &d)
		out, err := b.app.ResumeSession(ctx, d.ID)
		if err != nil {
			b.emitError(env.ID, err.Error())
			return
		}
		b.emitState()
		b.emit("session.history", b.sessionHistory())
		b.reply(env.ID, "session.resumed", map[string]any{"output": out})
	case "commands.list":
		items := make([]CommandInfo, 0, len(b.app.CommandList()))
		for _, c := range b.app.CommandList() {
			items = append(items, CommandInfo{Name: c.Name, Description: c.Description, Usage: c.Usage, Aliases: c.Aliases})
		}
		b.reply(env.ID, "commands", CommandsData{Items: items})
	case "subagents.list":
		b.reply(env.ID, "subagents", SubagentsData{Items: toSubagents(b.app.SubagentList())})
	case "permission.respond":
		var d PermissionResponseData
		if err := json.Unmarshal(env.Data, &d); err != nil {
			b.emitError(env.ID, err.Error())
			return
		}
		b.respondPermission(d.RequestID, d.Decision)
		b.reply(env.ID, "permission.ok", map[string]any{"ok": true})
	default:
		b.emitError(env.ID, "unknown request type: "+env.Type)
	}
}

func (b *Bridge) startTurn(text string) string {
	turnID := fmt.Sprintf("turn-%d", b.turnSeq.Add(1))
	if text == "" {
		b.emit("turn.done", TurnDoneData{TurnID: turnID, Error: "empty input"})
		return turnID
	}

	b.runMu.Lock()
	if b.busy {
		b.runMu.Unlock()
		b.emit("notice", NoticeData{TurnID: turnID, Text: "A turn is already running.", Kind: "warn"})
		return turnID
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	b.busy = true
	b.ui.SetTurn(turnID)
	b.runMu.Unlock()

	b.emit("user.message", UserMessageData{TurnID: turnID, Text: text})
	go func() {
		out, err := b.app.Process(ctx, text)
		b.runMu.Lock()
		b.cancel = nil
		b.busy = false
		b.runMu.Unlock()

		inTok, outTok := b.app.Usage()
		td := TurnDoneData{TurnID: turnID, Output: out, TokensIn: inTok, TokensOut: outTok}
		if err != nil {
			if ctx.Err() != nil {
				td.Stopped = true
			} else {
				td.Error = err.Error()
			}
		}
		b.emit("turn.done", td)
		b.emitState()
		b.emit("subagents", SubagentsData{Items: toSubagents(b.app.SubagentList())})
	}()
	return turnID
}

func (b *Bridge) cancelCurrent() {
	b.runMu.Lock()
	cancel := b.cancel
	b.runMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (b *Bridge) state() StateData {
	s := b.app.Session
	sessionID, sessionName := "", ""
	if s != nil {
		sessionID = s.Header.ID
		sessionName = s.Header.Name
	}
	in, out := b.app.Usage()
	cw := b.app.Provider.Capabilities(b.app.Model).ContextWindow
	return StateData{
		Model:         b.app.CurrentModel(),
		Mode:          b.app.CurrentMode().String(),
		Workspace:     b.app.WorkspaceDir(),
		SessionID:     sessionID,
		SessionName:   sessionName,
		TokensIn:      in,
		TokensOut:     out,
		ContextWindow: cw,
	}
}

func (b *Bridge) sessionHistory() SessionHistoryData {
	s := b.app.Session
	if s == nil {
		return SessionHistoryData{}
	}
	msgs := s.Messages()
	out := make([]HistoryMessage, 0, len(msgs))
	for _, m := range msgs {
		hm := HistoryMessage{Role: string(m.Role), Text: m.Text}
		for _, tc := range m.ToolCalls {
			hm.ToolCalls = append(hm.ToolCalls, HistoryToolCall{ID: tc.ID, Name: tc.Name, Input: string(tc.Input)})
		}
		for _, tr := range m.ToolResults {
			hm.ToolResults = append(hm.ToolResults, HistoryToolResult{ToolUseID: tr.ToolUseID, Content: tr.Content, IsError: tr.IsError})
		}
		out = append(out, hm)
	}
	return SessionHistoryData{SessionID: s.Header.ID, Messages: out}
}

func (b *Bridge) emitHello() {
	s := b.app.Session
	sessionID := ""
	if s != nil {
		sessionID = s.Header.ID
	}
	b.emit("hello", HelloData{
		ProtocolVersion: ProtocolVersion,
		Product:         b.app.ProductName(),
		Version:         b.app.Version(),
		Workspace:       b.app.WorkspaceDir(),
		Model:           b.app.CurrentModel(),
		Mode:            b.app.CurrentMode().String(),
		SessionID:       sessionID,
	})
}

func (b *Bridge) emitState() { b.emit("state", b.state()) }

func (b *Bridge) emitToolStart(turnID, name, input string) {
	toolID := fmt.Sprintf("tool-%d", b.toolSeq.Add(1))
	b.permMu.Lock()
	b.lastToolID = toolID
	b.permMu.Unlock()
	b.emit("tool.start", ToolStartData{TurnID: turnID, ToolID: toolID, Name: name, Input: input})
}

func (b *Bridge) lastTool() string {
	b.permMu.Lock()
	defer b.permMu.Unlock()
	return b.lastToolID
}

func (b *Bridge) emitToolResult(turnID, name string, res tools.Result) {
	b.emit("tool.result", ToolResultData{TurnID: turnID, ToolID: b.lastTool(), Name: name, Content: res.Content, IsError: res.IsError})
	b.emit("subagents", SubagentsData{Items: toSubagents(b.app.SubagentList())})
}

func (b *Bridge) requestPermission(turnID string, a permissions.Action) permissions.Decision {
	reqID := fmt.Sprintf("perm-%d", b.reqSeq.Add(1))
	ch := make(chan permissions.Decision, 1)
	b.permMu.Lock()
	b.permWait[reqID] = ch
	b.permMu.Unlock()
	b.emit("permission.request", PermissionRequestData{RequestID: reqID, TurnID: turnID, Action: a})
	dec := <-ch
	b.permMu.Lock()
	delete(b.permWait, reqID)
	b.permMu.Unlock()
	return dec
}

func (b *Bridge) respondPermission(reqID string, dec permissions.Decision) {
	b.permMu.Lock()
	ch := b.permWait[reqID]
	b.permMu.Unlock()
	if ch != nil {
		select {
		case ch <- dec:
		default:
		}
	}
}

func (b *Bridge) watchUpdates(ctx context.Context) {
	info := update.Check(ctx, b.app.Version())
	if info.Available {
		st := b.state()
		st.UpdatesAvailable = true
		st.UpdateLatest = info.Latest
		b.emit("state", st)
	}
}

func (b *Bridge) emit(kind string, data any) {
	env := Envelope{V: ProtocolVersion, Type: kind, Data: mustJSON(data)}
	b.write(env)
}

func (b *Bridge) reply(reqID, kind string, data any) {
	env := Envelope{V: ProtocolVersion, Type: kind, ReqID: reqID, OK: true, Data: mustJSON(data)}
	b.write(env)
}

func (b *Bridge) emitError(reqID, msg string) {
	env := Envelope{V: ProtocolVersion, Type: "error", ReqID: reqID, OK: false, Error: msg}
	b.write(env)
}

func (b *Bridge) write(env Envelope) {
	b.writeMu.Lock()
	defer b.writeMu.Unlock()
	enc := json.NewEncoder(b.out)
	_ = enc.Encode(env)
}

func toSubagents(items []subagent.Record) []SubagentInfo {
	out := make([]SubagentInfo, 0, len(items))
	for _, it := range items {
		out = append(out, SubagentInfo{Num: it.Num, Task: it.Task, Status: it.Status, Output: it.Output, Events: it.Events, Error: it.Error})
	}
	return out
}
