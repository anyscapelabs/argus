package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"argus-code/internal/commands"
	"argus-code/internal/git"
	"argus-code/internal/modes"
	"argus-code/internal/provider"
	"argus-code/internal/secrets"
	"argus-code/internal/session"
	"argus-code/internal/update"
)

func (a *App) handleCommand(ctx context.Context, input string) (string, error) {
	name, args, _ := commands.Parse(input)
	cmd, ok := a.Commands.Get(name)
	if !ok {
		return "unknown command: /" + name + " (try /help)", nil
	}
	if cmd.Kind == commands.Custom || cmd.Kind == commands.Skill || cmd.Kind == commands.Prompt {
		prompt := commands.ExpandCustom(cmd, args)
		return a.Process(ctx, prompt)
	}

	switch name {
	case "plan":
		a.SetMode(modes.Plan)
		if args != "" {
			return a.Process(ctx, args)
		}
		return "", nil
	case "build":
		a.SetMode(modes.Build)
		return "", nil
	case "auto":
		a.SetMode(modes.Auto)
		return "", nil
	case "mode":
		if args == "" {
			return a.Mode.String(), nil
		}
		a.SetMode(modes.Parse(args))
		return "", nil

	case "sessions", "history", "ls":
		return a.listSessions(args)
	case "resume", "continue":
		return a.resume(args)
	case "fork":
		return a.fork()
	case "rename":
		if a.Session != nil && args != "" {
			_ = a.Session.Rename(args)
		}
		return "renamed", nil
	case "clear", "new", "reset":
		a.Session = nil
		a.messages = nil
		return "new session", nil
	case "compact":
		a.messages = compactMessages(a.messages)
		return "compacted", nil
	case "context":
		return a.contextReport(), nil
	case "export":
		return a.export(args)
	case "rewind", "undo", "checkpoint":
		return a.rewind(args)
	case "session":
		if a.Session != nil {
			return fmt.Sprintf("session %s (%s) %s", a.Session.Header.ID, a.Session.Header.Name, a.Session.Path), nil
		}
		return "no session", nil

	case "init":
		return a.initProject()
	case "memory":
		if args != "" {
			if a.Memory != nil {
				_ = a.Memory.Note(args)
			}
			return "noted", nil
		}
		if a.Memory != nil {
			return a.Memory.SystemBlock(), nil
		}
		return "", nil
	case "add-dir":
		if args != "" {
			a.Permissions.ExtraDirs = append(a.Permissions.ExtraDirs, args)
			a.ToolCtx.ExtraDirs = append(a.ToolCtx.ExtraDirs, args)
		}
		return "added dir", nil

	case "effort":
		if args == "" {
			return a.Effort, nil
		}
		e := strings.ToLower(strings.TrimSpace(args))
		if e != "low" && e != "medium" && e != "high" {
			return "usage: /effort [low|medium|high]", nil
		}
		a.Effort = e
		return "", nil
	case "models":
		infos, err := a.ListModels(ctx)
		if err != nil {
			return "could not list models: " + err.Error(), nil
		}
		var b strings.Builder
		for _, m := range infos {
			b.WriteString(m.ID + "\n")
		}
		return strings.TrimRight(b.String(), "\n"), nil
	case "providers", "provider":
		return a.listProviders()
	case "login", "logout":
		out, _ := git.GHAuthStatus(ctx)
		return strings.TrimSpace(out), nil
	case "cost", "usage":
		in, out := a.Usage()
		return fmt.Sprintf("tokens: in=%d out=%d", in, out), nil

	case "relevance", "remember":
		return a.relevanceCommand(args)

	case "git", "diff":
		if git.IsRepo(a.Workspace) {
			s, _ := git.Status(a.Workspace)
			return s, nil
		}
		return "not a git repo", nil
	case "commit":
		msg := args
		if msg == "" {
			msg = "Argus Code changes"
		}
		if err := git.CommitAll(ctx, a.Workspace, msg); err != nil {
			return "", err
		}
		return "committed", nil
	case "push":
		if err := git.Push(ctx, a.Workspace, git.PushOptions{SetUpstream: true, AllowProtected: a.Permissions.AllowPush}); err != nil {
			return "", err
		}
		return "pushed", nil
	case "pr":
		title := args
		if title == "" {
			title = "Argus Code changes"
		}
		out, err := git.CreatePR(ctx, a.Workspace, title, "Created by Argus Code", true)
		if err != nil {
			return "", err
		}
		return out, nil
	case "sync":
		s, _ := git.Status(a.Workspace)
		return s, nil

	case "permissions", "allow", "deny":
		return "permissions: deny-first; protected paths (.env,.git,.ssh,.aws,secrets) always denied; workspace-confined writes; use /mode", nil
	case "sandbox":
		return "sandbox: workspace-confined writes; protected paths; dangerous-command guard; (OS sandbox planned)", nil
	case "config", "settings":
		return a.Summary(), nil
	case "status":
		return a.Summary(), nil
	case "doctor":
		return a.doctor(ctx), nil
	case "help", "commands", "skills":
		return a.help(), nil
	case "version":
		return ProductName + " " + Version, nil
	case "update":
		return a.checkUpdate(ctx), nil
	case "quit", "exit", "q":
		return "__quit__", nil
	}
	return "unknown command: /" + name, nil
}

func (a *App) listSessions(query string) (string, error) {
	var infos []session.Info
	var err error
	if query != "" {
		infos, err = session.Search(a.Workspace, query)
	} else {
		infos, err = session.List(a.Workspace)
	}
	if err != nil {
		return "", err
	}
	if len(infos) == 0 {
		return "no previous sessions", nil
	}
	var b strings.Builder
	for _, in := range infos {
		name := in.Name
		if name == "" {
			name = in.Summary
		}
		fmt.Fprintf(&b, "%s  %s  %s  %s\n", in.ID, in.Mode, in.Updated, truncate(name, 60))
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func (a *App) resume(query string) (string, error) {
	s, err := session.Find(a.Workspace, query)
	if err != nil {
		return "", err
	}
	a.Session = s
	a.messages = s.Messages()
	return fmt.Sprintf("resumed %s (%d messages)", s.Header.ID, len(a.messages)), nil
}

func (a *App) fork() (string, error) {
	if a.Session == nil {
		return "no session", nil
	}
	n, err := session.Fork(a.Session)
	if err != nil {
		return "", err
	}
	a.Session = n
	return "forked " + n.Header.ID, nil
}

func (a *App) contextReport() string {
	tokens := provider.MessagesTokens(a.messages)
	cap := a.Provider.Capabilities(a.Model).ContextWindow
	return fmt.Sprintf("messages=%d tokens≈%d window=%d mode=%s", len(a.messages), tokens, cap, a.Mode)
}

func (a *App) export(path string) (string, error) {
	if a.Session == nil {
		return "no session", nil
	}
	if path == "" {
		path = a.Session.Header.ID + ".md"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", a.Session.Header.Name)
	for _, e := range a.Session.Entries {
		if e.Kind != "message" {
			continue
		}
		b.WriteString("## " + string(e.Role) + "\n\n" + secrets.Redact(e.Text) + "\n\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	return "exported " + path, nil
}

func (a *App) rewind(id string) (string, error) {
	cps, _ := a.Checkpoints.List()
	if len(cps) == 0 {
		return "no checkpoints", nil
	}
	target := cps[len(cps)-1].ID
	if id != "" {
		target = id
	}
	if err := a.Checkpoints.Undo(target); err != nil {
		return "", err
	}
	return "rewound " + target, nil
}

func (a *App) initProject() (string, error) {
	path := filepath.Join(a.Workspace, "ARGUS.md")
	if _, err := os.Stat(path); err == nil {
		return "ARGUS.md already exists", nil
	}
	content := "# ARGUS.md\n\nProject instructions for Argus Code.\n\n## Overview\n\n## Build & test\n\n## Conventions\n\n## Do / Don't\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	return "created ARGUS.md", nil
}

func (a *App) listProviders() (string, error) {
	cfg, err := loadProviders(a.Workspace, a.Opts.RouterURL, a.Opts.ServiceKey)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, m := range cfg.FlattenModels() {
		keySet := m.ResolveAPIKey() != "" || isOllama(m.Provider)
		fmt.Fprintf(&b, "%s/%s key=%v\n", m.Provider, m.ID, keySet)
	}
	if b.Len() == 0 {
		return "no providers configured", nil
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func isOllama(p string) bool { return strings.EqualFold(p, "ollama") }

func (a *App) relevanceCommand(args string) (string, error) {
	if a.Relevance == nil {
		return "relevance unavailable", nil
	}
	fields := strings.Fields(args)
	sub := ""
	if len(fields) > 0 {
		sub = fields[0]
	}
	rest := strings.TrimSpace(strings.TrimPrefix(args, sub))
	switch sub {
	case "", "list", "show":
		prefs := a.Relevance.All()
		if len(prefs) == 0 {
			return "no tracked preferences yet", nil
		}
		var b strings.Builder
		for _, p := range prefs {
			mark := " "
			if p.Pinned {
				mark = "*"
			}
			if p.Muted {
				mark = "-"
			}
			fmt.Fprintf(&b, "%s %s [%s/%s] %s (%s)\n", p.ID, mark, p.Scope, p.Category, p.Text, p.Source)
		}
		return strings.TrimRight(b.String(), "\n"), nil
	case "add":
		if rest == "" {
			return "usage: /relevance add <text>", nil
		}
		_ = a.Relevance.AddPreference(rest, "other", "project", "explicit")
		return "added preference", nil
	case "forget", "remove", "rm":
		_ = a.Relevance.Forget(rest)
		return "forgotten", nil
	case "pin":
		_ = a.Relevance.SetPinned(rest, true)
		return "pinned", nil
	case "unpin":
		_ = a.Relevance.SetPinned(rest, false)
		return "unpinned", nil
	case "mute":
		_ = a.Relevance.SetMuted(rest, true)
		return "muted", nil
	case "unmute":
		_ = a.Relevance.SetMuted(rest, false)
		return "unmuted", nil
	case "clear":
		_ = a.Relevance.Clear(rest)
		return "cleared", nil
	case "export":
		data, _ := a.Relevance.Export()
		return string(data), nil
	case "off":
		a.Relevance.SetEnabled(false)
		return "relevance off", nil
	case "on":
		a.Relevance.SetEnabled(true)
		return "relevance on", nil
	case "score":
		scored := a.Relevance.Score(rest, a.Relevance.All())
		var b strings.Builder
		for _, s := range scored {
			fmt.Fprintf(&b, "%.2f %s\n", s.Score, s.Preference.Text)
		}
		return strings.TrimRight(b.String(), "\n"), nil
	default:
		return "usage: /relevance [list|add|forget|pin|unpin|mute|unmute|clear|export|off|on|score]", nil
	}
}

func (a *App) checkUpdate(ctx context.Context) string {
	info := update.Check(ctx, Version)
	if !info.Available {
		return "no updates available (" + ProductName + " " + Version + ")"
	}
	return "updates available: " + info.Latest + " (current " + info.Current + ")"
}

func (a *App) help() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n\n", ProductName, Version)
	for _, c := range a.Commands.List() {
		fmt.Fprintf(&b, "/%-12s %s\n", c.Name, c.Description)
	}
	b.WriteString("\nPrefixes: ! shell, @file mention, / command\n")
	return b.String()
}

func (a *App) doctor(ctx context.Context) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s\n", ProductName, Version)
	fmt.Fprintf(&b, "workspace: %s\n", a.Workspace)
	fmt.Fprintf(&b, "go tools: git=%v gh=%v\n", which("git"), which("gh"))
	fmt.Fprintf(&b, "git repo: %v branch=%s\n", git.IsRepo(a.Workspace), git.Branch(a.Workspace))
	fmt.Fprintf(&b, "provider: %s model=%s\n", a.ProviderName, a.Model)
	fmt.Fprintf(&b, ".env present: %v\n", fileExists(secrets.EnvFile()))
	for _, k := range []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GITHUB_TOKEN", "OLLAMA_HOST"} {
		fmt.Fprintf(&b, "%s set=%v\n", k, secrets.IsSet(k))
	}
	fmt.Fprintf(&b, "argus home: %s\n", secrets.ArgusHome())
	return b.String()
}

func which(name string) bool {
	for _, dir := range strings.Split(os.Getenv("PATH"), string(os.PathListSeparator)) {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func compactMessages(msgs []provider.Message) []provider.Message {
	if len(msgs) <= 6 {
		return msgs
	}
	var b strings.Builder
	for _, m := range msgs[:len(msgs)-6] {
		if m.Text != "" {
			b.WriteString(string(m.Role) + ": " + truncate(m.Text, 200) + "\n")
		}
	}
	out := []provider.Message{{Role: provider.RoleSystem, Text: "[compacted]\n" + truncate(b.String(), 4000)}}
	out = append(out, msgs[len(msgs)-6:]...)
	return out
}
