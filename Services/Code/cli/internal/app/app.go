package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"argus-code/internal/agent"
	"argus-code/internal/checkpoint"
	"argus-code/internal/commands"
	agentctx "argus-code/internal/context"
	"argus-code/internal/git"
	"argus-code/internal/memory"
	"argus-code/internal/modes"
	"argus-code/internal/permissions"
	"argus-code/internal/provider"
	"argus-code/internal/relevance"
	"argus-code/internal/secrets"
	"argus-code/internal/session"
	"argus-code/internal/subagent"
	"argus-code/internal/tools"
)

const Version = "0.1.0"
const ProductName = "Argus Code"

type Options struct {
	Workspace       string
	Model           string
	Provider        string
	Mode            modes.Mode
	Continue        bool
	Resume          string
	NoSession       bool
	Print           bool
	PrintFormat     string
	ProvidersConfig string
	MaxSteps        int
	AutoPush        bool
	Effort          string
	// RouterURL and ServiceKey are supplied only by the bundled desktop host
	// over stdin. They are never loaded from environment variables or persisted.
	RouterURL      string
	ServiceKey     string
	ApproveActions bool
}

type App struct {
	Opts         Options
	Workspace    string
	Mode         modes.Mode
	Provider     provider.Provider
	Model        string
	ProviderName string
	Providers    *providersHolder
	Memory       *memory.Store
	Relevance    *relevance.Store
	Permissions  *permissions.Engine
	Tools        *tools.Registry
	ToolCtx      *tools.Context
	Commands     *commands.Registry
	Session      *session.Session
	Checkpoints  *checkpoint.Store
	Todo         *tools.TodoList

	mu        sync.Mutex
	usageIn   int
	usageOut  int
	Effort    string
	Subagents *subagent.Manager
	messages  []provider.Message

	UI             agent.UI
	NonInteractive bool
}

type providersHolder struct {
	cfg loadedConfig
}

func Run(opts Options, ui agent.UI, nonInteractive bool) error {
	a, err := New(opts, ui, nonInteractive)
	if err != nil {
		return err
	}
	return a.Serve(context.Background())
}

func New(opts Options, ui agent.UI, nonInteractive bool) (*App, error) {
	workspace := opts.Workspace
	if workspace == "" {
		workspace = os.Getenv("PWD")
		if workspace == "" {
			workspace, _ = os.Getwd()
		}
	}
	workspace, _ = filepath.Abs(workspace)

	hostedByDesktop := strings.TrimSpace(opts.RouterURL) != "" && strings.TrimSpace(opts.ServiceKey) != ""
	if !hostedByDesktop {
		if envPath := secrets.EnvFile(); envPath != "" {
			_ = secrets.Load(envPath)
		}
		_ = secrets.Load(filepath.Join(workspace, ".env"))
		_ = secrets.Load(filepath.Join(secrets.ArgusHome(), ".env"))
		if opts.ProvidersConfig != "" {
			_ = os.Setenv("ARGUS_PROVIDERS_CONFIG", opts.ProvidersConfig)
		}
	}

	cfg, err := loadProviders(workspace, opts.RouterURL, opts.ServiceKey)
	if err != nil {
		return nil, err
	}

	mode := opts.Mode
	if mode == "" {
		if v := secrets.Get("ARGUS_MODE"); v != "" {
			mode = modes.Parse(v)
		} else {
			mode = modes.Build
		}
	}

	modelID := opts.Model
	if modelID == "" {
		modelID = secrets.Get("ARGUS_MODEL")
	}
	if modelID == "" {
		modelID = cfg.DefaultModel
	}

	prov, model, err := buildProvider(cfg, modelID, opts.Provider)
	if err != nil {
		return nil, err
	}

	a := &App{
		Opts:           opts,
		Workspace:      workspace,
		Mode:           mode,
		Provider:       prov,
		Model:          model,
		ProviderName:   prov.Name(),
		Memory:         memory.Open(workspace),
		Relevance:      relevance.Open(workspace),
		Tools:          tools.DefaultRegistry(),
		Commands:       commands.Builtins(),
		Checkpoints:    checkpoint.Open(workspace),
		Todo:           &tools.TodoList{},
		UI:             ui,
		NonInteractive: nonInteractive,
		Effort:         effortOrDefault(opts.Effort),
		Subagents:      subagent.NewManager(),
	}
	a.Tools.Register(subagent.Spawn{Manager: a.Subagents})
	a.Tools.Register(tools.Terminal{})
	commands.LoadCustom(workspace, a.Commands)

	a.Permissions = &permissions.Engine{
		Mode:           mode,
		Workspace:      workspace,
		AllowPush:      opts.AutoPush,
		NonInteractive: nonInteractive,
	}
	a.ToolCtx = &tools.Context{
		Workspace:   workspace,
		Mode:        mode,
		Permissions: a.Permissions,
		Relevance:   a.Relevance,
		Memory:      a.Memory,
		Todo:        a.Todo,
		Provider:    prov,
		Model:       model,
		RouterURL:   opts.RouterURL,
		ServiceKey:  opts.ServiceKey,
		Ask:         a.askPermission,
		Notice:      a.notice,
	}

	if !opts.NoSession {
		if err := a.openSession(opts); err != nil {
			return nil, err
		}
	}
	return a, nil
}

func (a *App) openSession(opts Options) error {
	if opts.Resume != "" {
		s, err := session.Find(a.Workspace, opts.Resume)
		if err != nil {
			return err
		}
		a.Session = s
		a.messages = s.Messages()
		return nil
	}
	if opts.Continue {
		s, err := session.Find(a.Workspace, "")
		if err == nil {
			a.Session = s
			a.messages = s.Messages()
			return nil
		}
	}
	a.Session = nil
	return nil
}

func (a *App) CurrentMode() modes.Mode { return a.Mode }

func (a *App) CurrentModel() string { return a.Model }

func (a *App) ProductName() string { return ProductName }

func (a *App) Version() string { return Version }

func (a *App) SetUI(u agent.UI) {
	a.UI = u
	a.ToolCtx.Notice = a.notice
}

func (a *App) CommandList() []commands.Command { return a.Commands.List() }

func (a *App) ListSessions(ctx context.Context) ([]session.Info, error) {
	return session.List(a.Workspace)
}

func (a *App) ResumeSession(ctx context.Context, id string) (string, error) {
	s, err := session.Find(a.Workspace, id)
	if err != nil {
		return "", err
	}
	a.Session = s
	a.messages = s.Messages()
	return "resumed " + s.Header.ID, nil
}

func (a *App) LoadMessages(msgs []provider.Message) {
	a.messages = append([]provider.Message(nil), msgs...)
}

func (a *App) SubagentList() []subagent.Record {
	if a.Subagents == nil {
		return nil
	}
	return a.Subagents.List()
}

func (a *App) FilterCommands(prefix string) []commands.Command { return a.Commands.Filter(prefix) }

func (a *App) WorkspaceDir() string { return a.Workspace }

func (a *App) SetMode(m modes.Mode) {
	a.Mode = m
	a.Permissions.Mode = m
	a.ToolCtx.Mode = m
	if a.Session != nil {
		a.Session.Header.Mode = m.String()
	}
}

func (a *App) SetModel(id string) error {
	if a.Opts.RouterURL == "" || a.Opts.ServiceKey == "" {
		_ = secrets.Load(filepath.Join(a.Workspace, ".env"))
		_ = secrets.Load(secrets.EnvFile())
	}
	cfg, err := loadProviders(a.Workspace, a.Opts.RouterURL, a.Opts.ServiceKey)
	if err != nil {
		return err
	}
	if _, _, ok := cfg.FindModel(id); ok {
		prov, model, err := buildProvider(cfg, id, "")
		if err != nil {
			return err
		}
		a.Provider = prov
		a.Model = model
		a.ProviderName = prov.Name()
	} else {
		a.Model = id
	}
	a.ToolCtx.Provider = a.Provider
	a.ToolCtx.Model = a.Model
	if a.Session != nil {
		a.Session.Header.Model = a.Model
	}
	return nil
}

func (a *App) ListModels(ctx context.Context) ([]provider.ModelInfo, error) {
	var out []provider.ModelInfo
	seen := map[string]bool{}
	add := func(m provider.ModelInfo) {
		key := m.Provider + "/" + m.ID
		if m.ID == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, m)
	}
	if cfg, err := loadProviders(a.Workspace, a.Opts.RouterURL, a.Opts.ServiceKey); err == nil {
		for _, m := range cfg.FlattenModels() {
			add(provider.ModelInfo{ID: m.ID, Provider: m.Provider, DisplayName: m.Provider + "/" + m.ID, Capabilities: provider.Capabilities{Tools: true, Streaming: true}})
		}
	}
	if a.Provider != nil {
		if plist, err := a.Provider.ListModels(ctx); err == nil {
			for _, m := range plist {
				if m.Provider == "" {
					m.Provider = a.ProviderName
				}
				add(m)
			}
		}
	}
	return out, nil
}

func (a *App) askPermission(action permissions.Action) permissions.Decision {
	if a.Permissions != nil {
		d := a.Permissions.Check(action)
		if d == permissions.Deny {
			return permissions.Deny
		}
		if d == permissions.Allow {
			return permissions.Allow
		}
	}
	if a.NonInteractive || a.Permissions.NonInteractive {
		return permissions.Deny
	}
	if a.Mode.AutoApprove() {
		return permissions.Allow
	}
	if a.UI != nil {
		return a.UI.AskPermission(action)
	}
	return permissions.Ask
}

func (a *App) notice(s string) {
	if a.UI != nil {
		a.UI.Notice(s)
	}
}

func (a *App) Serve(ctx context.Context) error { return nil }

func (a *App) Process(ctx context.Context, userInput string) (string, error) {
	if strings.HasPrefix(strings.TrimSpace(userInput), "/") {
		return a.handleCommand(ctx, strings.TrimSpace(userInput))
	}
	input := a.expandMentions(userInput)
	a.captureRelevance(userInput)
	if !a.Opts.NoSession && a.Session == nil {
		if ns, err := session.New(a.Workspace, a.Model, a.Mode.String()); err == nil {
			a.Session = ns
		}
	}
	if a.Session != nil {
		_ = a.Session.AppendMessage(provider.Message{Role: provider.RoleUser, Text: input})
	}
	system := agentctx.BuildSystem(a.Workspace, a.Mode, a.Memory, a.Relevance)
	cfg := agent.Config{
		Provider:      a.Provider,
		Model:         a.Model,
		System:        system,
		Workspace:     a.Workspace,
		Mode:          a.Mode,
		Permissions:   a.Permissions,
		MaxSteps:      a.Opts.MaxSteps,
		Effort:        a.Effort,
		Tools:         a.Tools,
		ToolContext:   a.ToolCtx,
		ContextWindow: a.Provider.Capabilities(a.Model).ContextWindow,
		AutoCompact:   true,
		OnMessage: func(m provider.Message) {
			if a.Session != nil {
				_ = a.Session.AppendMessage(m)
			}
		},
		Snapshot: func(tool string, input []byte) {
			var probe struct {
				Path string `json:"path"`
			}
			_ = json.Unmarshal(input, &probe)
			var paths []string
			if probe.Path != "" {
				p := probe.Path
				if !filepath.IsAbs(p) {
					p = filepath.Join(a.Workspace, p)
				}
				paths = []string{p}
			}
			_, _ = a.Checkpoints.Create(tool, paths, a.Workspace)
		},
	}
	msgs := append(append([]provider.Message{}, a.messages...), provider.Message{Role: provider.RoleUser, Text: input})
	updated, res, err := agent.Run(ctx, a.UI, cfg, msgs)
	a.messages = updated
	a.mu.Lock()
	a.usageIn += res.UsageIn
	a.usageOut += res.UsageOut
	a.mu.Unlock()
	a.recordWork(userInput, res.Text)
	return res.Text, err
}

func (a *App) captureRelevance(userInput string) {
	if a.Relevance == nil || !a.Relevance.Enabled() {
		return
	}
	for _, p := range relevance.CaptureFromUserText(userInput, "project") {
		_ = a.Relevance.AddPreference(p.Text, p.Category, p.Scope, "inferred")
	}
}

func (a *App) recordWork(userInput, output string) {
	if a.Memory == nil {
		return
	}
	work := "last task: " + truncate(userInput, 120) + "\nmode: " + a.Mode.String() + "\n"
	_ = a.Memory.SetCurrentWork(work)
	handoff := "last task: " + truncate(userInput, 200) + "\nmode: " + a.Mode.String() +
		"\nsummary: " + truncate(output, 600) + "\n"
	_ = a.Memory.WriteHandoff(handoff)
}

func (a *App) expandMentions(input string) string {
	var extras []string
	fields := strings.Fields(input)
	for _, f := range fields {
		if !strings.HasPrefix(f, "@") {
			continue
		}
		path := strings.TrimPrefix(f, "@")
		path = strings.TrimSuffix(path, ",")
		abs := path
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(a.Workspace, abs)
		}
		if secrets.IsProtectedPath(abs) {
			continue
		}
		if data, err := os.ReadFile(abs); err == nil {
			extras = append(extras, "Contents of "+path+":\n```\n"+string(data)+"\n```")
		}
	}
	if len(extras) > 0 {
		return input + "\n\n" + strings.Join(extras, "\n\n")
	}
	return input
}

func (a *App) Usage() (int, int) { return a.usageIn, a.usageOut }

func (a *App) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", ProductName, Version)
	fmt.Fprintf(&b, "model: %s (%s)\n", a.Model, a.ProviderName)
	fmt.Fprintf(&b, "mode: %s\n", a.Mode)
	fmt.Fprintf(&b, "workspace: %s\n", a.Workspace)
	if git.IsRepo(a.Workspace) {
		fmt.Fprintf(&b, "git: %s branch=%s\n", git.RemoteURL(a.Workspace), git.Branch(a.Workspace))
	}
	if a.Session != nil {
		fmt.Fprintf(&b, "session: %s %s\n", a.Session.Header.ID, a.Session.Header.Name)
	}
	return b.String()
}

func effortOrDefault(e string) string {
	switch strings.ToLower(strings.TrimSpace(e)) {
	case "low", "high", "medium":
		return strings.ToLower(strings.TrimSpace(e))
	default:
		return "medium"
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
