package tui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"argus-code/internal/agent"
	"argus-code/internal/commands"
	"argus-code/internal/modes"
	"argus-code/internal/permissions"
	"argus-code/internal/provider"
	"argus-code/internal/render"
	"argus-code/internal/session"
	"argus-code/internal/subagent"
	"argus-code/internal/tools"
	"argus-code/internal/update"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type Backend interface {
	Process(ctx context.Context, s string) (string, error)
	CurrentMode() modes.Mode
	CurrentModel() string
	ProductName() string
	Version() string
	SetMode(m modes.Mode)
	SetModel(string) error
	ListModels(ctx context.Context) ([]provider.ModelInfo, error)
	ListSessions(ctx context.Context) ([]session.Info, error)
	ResumeSession(ctx context.Context, id string) (string, error)
	Summary() string
	FilterCommands(prefix string) []commands.Command
	CommandList() []commands.Command
	SetUI(u agent.UI)
	SubagentList() []subagent.Record
	WorkspaceDir() string
}

type streamMsg string
type toolStartMsg struct{ name, input string }
type toolResultMsg struct {
	name string
	res  tools.Result
}
type noticeMsg string
type permMsg permReq
type tickMsg struct{}

type thinkingMsg string

type sessionsLoadedMsg struct {
	items []session.Info
	err   error
}

type sessionResumedMsg struct{ out string }

type modelsLoadedMsg struct {
	items []provider.ModelInfo
	err   error
}

type doneMsg struct {
	out string
	err error
}

type permReq struct {
	a    permissions.Action
	resp chan permissions.Decision
}

type model struct {
	backend          Backend
	term             *teaTerm
	input            textarea.Model
	transcript       []string
	streamBuf        string
	status           string
	busy             bool
	perm             *permReq
	cancel           context.CancelFunc
	palette          []commands.Command
	palSel           int
	width            int
	height           int
	mode             modes.Mode
	updatesAvailable bool
	startedAt        time.Time
	tickCount        int
	modelPicker      *modelPicker
	sessionPicker    *sessionPicker
	subView          int
	streamed         bool
	thinkingBuf      string
	liveTokens       int
}

type sessionPicker struct {
	items []session.Info
	sel   int
}

type modelPicker struct {
	items []provider.ModelInfo
	sel   int
}

func Run(backend Backend) error {
	term := &teaTerm{}
	backend.SetUI(term)
	ti := textarea.New()
	ti.Placeholder = "Ask anything…  (/ for commands, ! shell, @file, shift+tab mode)"
	ti.Focus()
	ti.CharLimit = 0
	ti.SetWidth(80)
	ti.SetHeight(2)
	ti.ShowLineNumbers = false
	ti.Prompt = ""
	m := model{backend: backend, term: term, input: ti, mode: backend.CurrentMode(), status: backend.Summary()}
	prog := tea.NewProgram(m, tea.WithAltScreen())
	term.prog = prog
	_, err := prog.Run()
	return err
}

func (m model) Init() tea.Cmd { return tea.Batch(textarea.Blink, checkUpdate(m.backend)) }

type updateMsg bool

func checkUpdate(backend Backend) tea.Cmd {
	return func() tea.Msg {
		info := update.Check(context.Background(), backend.Version())
		return updateMsg(info.Available)
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.input.SetWidth(msg.Width - 4)
		m.input.SetHeight(2)
		return m, nil
	case thinkingMsg:
		m.thinkingBuf += string(msg)
		return m, nil
	case streamMsg:
		m.streamBuf += string(msg)
		m.streamed = true
		m.liveTokens += provider.EstimateTokens(string(msg))
		return m, nil
	case toolStartMsg:
		m.flushStream()
		m.transcript = append(m.transcript, m.renderToolCard(msg.name, msg.input))
		return m, nil
	case toolResultMsg:
		body := strings.TrimSpace(msg.res.Content)
		if body == "" {
			body = "(no output)"
		}
		lines := strings.Split(body, "\n")
		if len(lines) > 12 {
			lines = append(lines[:12], "...")
		}
		style := styleResult
		if msg.res.IsError {
			style = styleErr
		}
		joined := strings.Join(lines, "\n")
		if msg.name == "write_file" && !msg.res.IsError {
			joined = colorDiff(joined)
		}
		m.transcript = append(m.transcript, style.Render(joined))
		return m, nil
	case noticeMsg:
		m.flushStream()
		m.transcript = append(m.transcript, styleDim.Render(string(msg)))
		return m, nil
	case updateMsg:
		m.updatesAvailable = bool(msg)
		return m, nil
	case tickMsg:
		m.tickCount++
		if m.busy {
			return m, scheduleTick()
		}
		return m, nil
	case modelsLoadedMsg:
		if msg.err == nil {
			m.modelPicker = &modelPicker{items: msg.items, sel: 0}
		}
		return m, nil
	case sessionsLoadedMsg:
		if msg.err == nil {
			m.sessionPicker = &sessionPicker{items: msg.items, sel: 0}
		}
		return m, nil
	case sessionResumedMsg:
		m.sessionPicker = nil
		return m, nil
	case permMsg:
		req := permReq(msg)
		m.perm = &req
		return m, nil
	case doneMsg:
		m.flushStream()
		m.busy = false
		if msg.err != nil {
			m.transcript = append(m.transcript, styleErr.Render("error: "+msg.err.Error()))
		} else if !m.streamed && msg.out != "" && msg.out != "__quit__" {
			m.transcript = append(m.transcript, msg.out)
		}
		m.streamed = false
		m.refreshPalette()
		return m, nil
	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.refreshPalette()
	return m, cmd
}

func (m model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.subView > 0 {
		if msg.String() == "esc" {
			m.subView = 0
		}
		return m, nil
	}
	if s := msg.String(); strings.HasPrefix(s, "ctrl+") {
		if n, err := strconv.Atoi(strings.TrimPrefix(s, "ctrl+")); err == nil {
			num := n
			if num == 0 {
				num = 10
			}
			if num >= 1 && num <= 10 {
				for _, sa := range m.backend.SubagentList() {
					if sa.Num == num {
						m.subView = num
						return m, nil
					}
				}
			}
		}
	}
	if m.sessionPicker != nil {
		switch msg.String() {
		case "up", "k":
			m.sessionPicker.sel--
			if m.sessionPicker.sel < 0 {
				m.sessionPicker.sel = len(m.sessionPicker.items) - 1
			}
			return m, nil
		case "down", "j":
			m.sessionPicker.sel = (m.sessionPicker.sel + 1) % len(m.sessionPicker.items)
			return m, nil
		case "enter":
			if len(m.sessionPicker.items) > 0 {
				id := m.sessionPicker.items[m.sessionPicker.sel].ID
				backend := m.backend
				return m, func() tea.Msg {
					out, _ := backend.ResumeSession(context.Background(), id)
					return sessionResumedMsg{out: out}
				}
			}
			return m, nil
		case "esc":
			m.sessionPicker = nil
			return m, nil
		}
		return m, nil
	}
	if m.modelPicker != nil {
		switch msg.String() {
		case "up", "k":
			m.modelPicker.sel--
			if m.modelPicker.sel < 0 {
				m.modelPicker.sel = len(m.modelPicker.items) - 1
			}
			return m, nil
		case "down", "j":
			m.modelPicker.sel = (m.modelPicker.sel + 1) % len(m.modelPicker.items)
			return m, nil
		case "enter":
			if len(m.modelPicker.items) > 0 {
				_ = m.backend.SetModel(m.modelPicker.items[m.modelPicker.sel].ID)
			}
			m.modelPicker = nil
			return m, nil
		case "esc", "ctrl+c":
			m.modelPicker = nil
			return m, nil
		}
		return m, nil
	}
	if m.perm != nil {
		switch msg.String() {
		case "y", "Y", "enter":
			m.perm.resp <- permissions.Allow
			m.perm = nil
		case "a", "A":
			m.perm.resp <- permissions.Allow
			m.perm = nil
		case "n", "N", "esc":
			m.perm.resp <- permissions.Deny
			m.perm = nil
		case "ctrl+c":
			m.perm.resp <- permissions.Deny
			m.perm = nil
			return m, tea.Quit
		}
		return m, nil
	}

	switch msg.String() {
	case "ctrl+c":
		if m.cancel != nil {
			m.cancel()
		}
		return m, tea.Quit
	case "shift+tab":
		m.mode = m.backend.CurrentMode().Next()
		m.backend.SetMode(m.mode)
		return m, nil
	case "esc":
		if m.subView > 0 {
			m.subView = 0
			return m, nil
		}
		if m.busy && m.cancel != nil {
			m.cancel()
			m.busy = false
			m.transcript = append(m.transcript, styleDim.Render("[cancelled]"))
		}
		m.palette = nil
		return m, nil
	case "up":
		if len(m.palette) > 0 {
			m.palSel--
			if m.palSel < 0 {
				m.palSel = len(m.palette) - 1
			}
			return m, nil
		}
	case "down":
		if len(m.palette) > 0 {
			m.palSel = (m.palSel + 1) % len(m.palette)
			return m, nil
		}
	case "tab":
		if len(m.palette) > 0 {
			m.input.SetValue("/" + m.palette[m.palSel].Name + " ")
			m.input.CursorEnd()
			m.palette = nil
			return m, nil
		}
	case "enter":
		if len(m.palette) > 0 {
			name := m.palette[m.palSel].Name
			m.input.SetValue("/" + name)
			m.input.CursorEnd()
			m.palette = nil
			if name == "models" {
				return m.submit()
			}
			m.input.SetValue("/" + name + " ")
			return m, nil
		}
		return m.submit()
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.refreshPalette()
	return m, cmd
}

func (m *model) submit() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.input.Value())
	if text == "" {
		return *m, nil
	}
	m.input.SetValue("")
	m.palette = nil
	if !strings.HasPrefix(text, "/") {
		m.transcript = append(m.transcript, styleUser.Render("> "+text))
	}
	if text == "/quit" || text == "/exit" || text == "/q" {
		return *m, tea.Quit
	}
	if text == "/sessions" || text == "/history" {
		backend := m.backend
		return *m, func() tea.Msg {
			items, err := backend.ListSessions(context.Background())
			return sessionsLoadedMsg{items: items, err: err}
		}
	}
	if text == "/models" {
		backend := m.backend
		return *m, func() tea.Msg {
			items, err := backend.ListModels(context.Background())
			return modelsLoadedMsg{items: items, err: err}
		}
	}
	m.busy = true
	m.startedAt = time.Now()
	m.tickCount = 0
	m.streamed = false
	m.liveTokens = 0
	m.thinkingBuf = ""
	m.flushStream()
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	backend := m.backend
	cmd := func() tea.Msg {
		out, err := backend.Process(ctx, text)
		return doneMsg{out: out, err: err}
	}
	return *m, tea.Batch(cmd, scheduleTick())
}

func scheduleTick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func (m *model) flushStream() {
	if strings.TrimSpace(m.streamBuf) != "" {
		m.transcript = append(m.transcript, render.FormatCodeBlocks(strings.TrimRight(m.streamBuf, "\n")))
		m.streamBuf = ""
	}
}

func (m *model) refreshPalette() {
	val := m.input.Value()
	if strings.HasPrefix(val, "/") && !strings.Contains(val, " ") {
		m.palette = m.backend.FilterCommands(val)
		if m.palSel >= len(m.palette) {
			m.palSel = 0
		}
	} else {
		m.palette = nil
		m.palSel = 0
	}
}

func (m model) View() string {
	if m.subView > 0 {
		return m.renderSubagentView()
	}
	header := m.renderHeader()

	var inputParts []string
	if m.busy {
		inputParts = append(inputParts, m.renderThinking())
	}
	if len(m.palette) > 0 {
		inputParts = append(inputParts, m.renderPalette())
	}
	if m.perm != nil {
		inputParts = append(inputParts, m.renderPerm())
	}
	if m.sessionPicker != nil {
		inputParts = append(inputParts, m.renderSessionPicker())
	}
	if m.modelPicker != nil {
		inputParts = append(inputParts, m.renderModelPicker())
	}
	inputLine := styleInput.Render("> ") + m.input.View()
	inputParts = append(inputParts, inputLine)
	inputParts = append(inputParts, styleDim.Render("shift+tab mode · / commands · ! shell · @file · ctrl+c close · esc cancel"))
	inputSection := strings.Join(inputParts, "\n")

	transcript := append([]string{}, m.transcript...)
	if s := strings.TrimRight(m.streamBuf, "\n"); s != "" {
		transcript = append(transcript, s)
	}
	rendered := strings.Join(transcript, "\n")
	if strings.TrimSpace(m.thinkingBuf) != "" {
		rendered = styleThinkingBlock.Render("thinking\n"+m.thinkingBuf) + "\n" + rendered
	}
	if subs := m.renderSubagents(); subs != "" {
		rendered = subs + "\n" + rendered
	}
	rendered = lipgloss.NewStyle().Width(width(m.width)).Render(rendered)
	lines := strings.Split(rendered, "\n")

	height := m.height
	if height <= 0 {
		height = 24
	}
	midHeight := height - lipgloss.Height(header) - lipgloss.Height(inputSection) - 1
	if midHeight < 1 {
		midHeight = 1
	}
	if len(lines) > midHeight {
		lines = lines[len(lines)-midHeight:]
	}
	for len(lines) < midHeight {
		lines = append(lines, "")
	}
	middle := strings.Join(lines, "\n")

	return lipgloss.JoinVertical(lipgloss.Top, header, middle, inputSection)
}

func colorDiff(s string) string {
	var b strings.Builder
	for _, l := range strings.Split(s, "\n") {
		switch {
		case strings.HasPrefix(l, "+"):
			b.WriteString(styleDiffAdd.Render(l) + "\n")
		case strings.HasPrefix(l, "-"):
			b.WriteString(styleDiffDel.Render(l) + "\n")
		default:
			b.WriteString(l + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m model) renderToolCard(name, input string) string {
	label := name
	switch name {
	case "read_file":
		label = "ReadFile"
	case "write_file":
		label = "WriteFile"
	case "bash", "terminal":
		label = name
	}
	body := truncate(input, 200)
	if name == "bash" || name == "terminal" {
		body = "command: " + truncate(input, 200)
	}
	if name == "read_file" || name == "write_file" {
		return styleFileBlue.Render(label + "  " + body)
	}
	return styleTool.Render("▸ " + label + "  " + body)
}

func (m model) renderSubagentView() string {
	for _, sa := range m.backend.SubagentList() {
		if sa.Num != m.subView {
			continue
		}
		var b strings.Builder
		b.WriteString(styleHeader.Render("Subagent "+tuiItoa(sa.Num)) + styleDim.Render("  read-only - esc back to main") + "\n\n")
		b.WriteString(styleDim.Render("task: ") + sa.Task + "\n")
		b.WriteString(styleDim.Render("status: ") + sa.Status + "\n")
		if sa.Error != "" {
			b.WriteString(styleErr.Render("error: "+sa.Error) + "\n")
		}
		b.WriteString("\n" + styleDim.Render("events") + "\n")
		for _, e := range sa.Events {
			b.WriteString(styleDim.Render(e) + "\n")
		}
		b.WriteString("\n" + styleDim.Render("output") + "\n")
		b.WriteString(render.FormatCodeBlocks(sa.Output))
		return b.String()
	}
	return "Subagent not found"
}

func (m model) renderSubagents() string {
	subs := m.backend.SubagentList()
	if len(subs) == 0 {
		return ""
	}
	var b strings.Builder
	for _, sa := range subs {
		line := styleSubagent.Render("[subagent "+tuiItoa(sa.Num)+"] ") + truncate(sa.Task, 80) + styleDim.Render("  "+sa.Status+"  - ctrl+"+tuiItoa(sa.Num)+" view")
		b.WriteString(line + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m model) renderHeader() string {
	name := m.backend.ProductName()
	ver := m.backend.Version()
	title := styleHeader.Render(name + " v" + ver)
	meta := styleDim.Render("  · model "+m.backend.CurrentModel()+" · mode ") + styleMode.Render(m.backend.CurrentMode().String())
	update := ""
	if m.updatesAvailable {
		update = styleUpdate.Render("  · updates available")
	}
	return title + meta + update
}

func width(w int) int {
	if w <= 0 {
		return 80
	}
	return w
}

func (m model) renderThinking() string {
	elapsed := time.Since(m.startedAt).Round(100 * time.Millisecond)
	word := thinkingWord(m.tickCount / 8)
	counter := styleDim.Render(elapsed.String() + " · " + tuiItoa(m.liveTokens) + " tok")
	return styleThinking.Render(spinner(m.tickCount) + " " + word + " " + counter)
}

func (m model) renderSessionPicker() string {
	var b strings.Builder
	b.WriteString(styleDim.Render("select session (up/down enter esc)") + "\n")
	limit := 12
	for i, in := range m.sessionPicker.items {
		if i >= limit {
			break
		}
		name := in.Name
		if name == "" {
			name = in.Summary
		}
		line := in.ID + " " + truncate(name, 60)
		if i == m.sessionPicker.sel {
			b.WriteString(styleSel.Render(line) + "\n")
		} else {
			b.WriteString(styleDim.Render(line) + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m model) renderModelPicker() string {
	var b strings.Builder
	b.WriteString(styleDim.Render("select model (up/down enter esc cancel)") + "\n")
	limit := 12
	for i, it := range m.modelPicker.items {
		if i >= limit {
			break
		}
		line := it.ID
		if i == m.modelPicker.sel {
			b.WriteString(styleSel.Render(line) + "\n")
		} else {
			b.WriteString(styleDim.Render(line) + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m model) renderPalette() string {
	var b strings.Builder
	limit := 10
	for i, c := range m.palette {
		if i >= limit {
			break
		}
		name := "/" + c.Name
		desc := c.Description
		line := fmt.Sprintf("%-14s %s", name, desc)
		if i == m.palSel {
			b.WriteString(styleSel.Render(line) + "\n")
		} else {
			b.WriteString(styleDim.Render(line) + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func (m model) renderPerm() string {
	a := m.perm.a
	desc := a.Tool
	if a.Command != "" {
		desc = a.Tool + ": " + a.Command
	} else if a.Path != "" {
		desc = a.Tool + ": " + a.Path
	}
	return stylePerm.Render("permission: " + desc + "   [y]es [n]o [a]lways")
}

var (
	styleHeader   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("86"))
	styleDim      = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	styleUser     = lipgloss.NewStyle().Foreground(lipgloss.Color("111")).Bold(true)
	styleTool     = lipgloss.NewStyle().Foreground(lipgloss.Color("108"))
	styleResult   = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	styleErr      = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	styleSel      = lipgloss.NewStyle().Foreground(lipgloss.Color("86")).Bold(true)
	stylePerm     = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Bold(true)
	styleInput    = lipgloss.NewStyle().Foreground(lipgloss.Color("111")).Bold(true)
	styleUpdate   = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Bold(true)
	styleMode     = lipgloss.NewStyle().Foreground(lipgloss.Color("12")).Bold(true)
	styleSubagent = lipgloss.NewStyle().Foreground(lipgloss.Color("170")).Bold(true)
	styleThinkingBlock = lipgloss.NewStyle().Foreground(lipgloss.Color("245")).Italic(true)
	styleFileBlue   = lipgloss.NewStyle().Background(lipgloss.Color("24")).Foreground(lipgloss.Color("15")).Padding(0, 1)
	styleDiffAdd    = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	styleDiffDel    = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	styleThinking = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	styleInputBox = lipgloss.NewStyle()
)

type teaTerm struct {
	prog *tea.Program
}

func (t *teaTerm) Thinking(s string) { if t.prog != nil { t.prog.Send(thinkingMsg(s)) } }

func (t *teaTerm) StreamText(s string) {
	if t.prog != nil {
		t.prog.Send(streamMsg(s))
	}
}
func (t *teaTerm) ToolStart(name, input string) {
	if t.prog != nil {
		t.prog.Send(toolStartMsg{name, input})
	}
}
func (t *teaTerm) ToolResult(name string, res tools.Result) {
	if t.prog != nil {
		t.prog.Send(toolResultMsg{name, res})
	}
}
func (t *teaTerm) Notice(s string) {
	if t.prog != nil {
		t.prog.Send(noticeMsg(s))
	}
}
func (t *teaTerm) AskPermission(a permissions.Action) permissions.Decision {
	if t.prog == nil {
		return permissions.Deny
	}
	resp := make(chan permissions.Decision, 1)
	t.prog.Send(permMsg(permReq{a: a, resp: resp}))
	return <-resp
}
