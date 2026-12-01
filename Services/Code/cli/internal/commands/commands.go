package commands

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"argus-code/internal/secrets"
)

type Kind string

const (
	Local  Kind = "local"
	Prompt Kind = "prompt"
	Skill  Kind = "skill"
	Custom Kind = "custom"
)

type Command struct {
	Name         string
	Aliases      []string
	Description  string
	Kind         Kind
	Usage        string
	Body         string
	AllowedTools []string
}

type Registry struct {
	commands map[string]Command
}

func NewRegistry() *Registry { return &Registry{commands: map[string]Command{}} }

func (r *Registry) Register(c Command) {
	r.commands[c.Name] = c
	for _, a := range c.Aliases {
		r.commands[a] = c
	}
}

func (r *Registry) Get(name string) (Command, bool) {
	c, ok := r.commands[name]
	return c, ok
}

func (r *Registry) List() []Command {
	seen := map[string]bool{}
	var out []Command
	for _, c := range r.commands {
		if seen[c.Name] {
			continue
		}
		seen[c.Name] = true
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Registry) Filter(prefix string) []Command {
	prefix = strings.ToLower(strings.TrimPrefix(prefix, "/"))
	var out []Command
	for _, c := range r.List() {
		if strings.HasPrefix(strings.ToLower(c.Name), prefix) {
			out = append(out, c)
		}
	}
	return out
}

func Builtins() *Registry {
	r := NewRegistry()
	add := func(name, desc, usage string, kind Kind, aliases ...string) {
		r.Register(Command{Name: name, Description: desc, Usage: usage, Kind: kind, Aliases: aliases})
	}
	add("plan", "Enter read-only plan mode", "/plan [task]", Local)
	add("build", "Enter build mode (approve changes)", "/build", Local)
	add("auto", "Enter autonomous mode", "/auto", Local)
	add("mode", "Show or set mode", "/mode [plan|build|auto]", Local)
	add("effort", "Set model effort", "/effort [low|medium|high]", Local)
	add("sessions", "List previous sessions", "/sessions [search]", Local, "history", "ls")
	add("resume", "Resume a previous session", "/resume [id|name]", Local, "continue")
	add("fork", "Fork current session", "/fork", Local)
	add("rename", "Rename current session", "/rename <name>", Local)
	add("clear", "Start a new empty session", "/clear", Local, "new", "reset")
	add("compact", "Summarize conversation to free context", "/compact [focus]", Local)
	add("context", "Show context usage", "/context", Local)
	add("export", "Export session transcript", "/export [file]", Local)
	add("rewind", "Roll back to a checkpoint", "/rewind [id]", Local, "undo", "checkpoint")
	add("session", "Show current session info", "/session", Local)
	add("init", "Create a starter ARGUS.md", "/init", Local)
	add("memory", "Show/edit project memory", "/memory [note]", Local)
	add("add-dir", "Add an allowed directory", "/add-dir <path>", Local)
	add("models", "List and select models", "/models", Local)
	add("providers", "List configured providers", "/providers", Local, "provider")
	add("login", "GitHub auth status", "/login github", Local, "logout")
	add("cost", "Show token usage and cost", "/cost", Local, "usage")
	add("relevance", "Relevance: tracked preferences", "/relevance [list|add|forget|pin|mute|clear|export|off|on]", Local, "remember")
	add("git", "Git status/diff", "/git [status|diff]", Local, "diff")
	add("commit", "Commit changes", "/commit [message]", Local)
	add("push", "Push current branch (safe)", "/push", Local)
	add("pr", "Create a pull request", "/pr [title]", Local)
	add("sync", "Fetch + show status", "/sync", Local)
	add("permissions", "Show permission rules", "/permissions", Local, "allow", "deny")
	add("sandbox", "Show sandbox status", "/sandbox", Local)
	add("config", "Show configuration", "/config", Local, "settings")
	add("status", "Show status", "/status", Local)
	add("doctor", "Diagnose setup", "/doctor", Local)
	add("help", "List commands", "/help", Local)
	add("commands", "List commands", "/commands", Local, "skills")
	add("version", "Show version", "/version", Local)
	add("update", "Check for updates", "/update", Local)
	add("quit", "Exit", "/quit", Local, "exit", "q")
	return r
}

func LoadCustom(workspace string, r *Registry) {
	dirs := []string{
		filepath.Join(workspace, ".argus", "commands"),
		filepath.Join(secrets.ArgusHome(), "commands"),
	}
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			data, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				continue
			}
			name := strings.TrimSuffix(e.Name(), ".md")
			body := string(data)
			if i := strings.Index(body, "\n---"); i >= 0 {
			}
			r.Register(Command{Name: name, Description: firstLine(body), Kind: Custom, Body: body, Usage: "/" + name + " [args]"})
		}
	}
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimPrefix(s, "# ")
	if len(s) > 100 {
		s = s[:100]
	}
	return s
}

func ExpandCustom(c Command, args string) string {
	body := c.Body
	body = strings.ReplaceAll(body, "$ARGUMENTS", args)
	body = strings.ReplaceAll(body, "{{args}}", args)
	return body
}

func Parse(input string) (name, args string, ok bool) {
	input = strings.TrimSpace(input)
	if !strings.HasPrefix(input, "/") {
		return "", "", false
	}
	rest := strings.TrimPrefix(input, "/")
	if rest == "" {
		return "", "", true
	}
	if i := strings.IndexAny(rest, " \t\n"); i >= 0 {
		return rest[:i], strings.TrimSpace(rest[i+1:]), true
	}
	return rest, "", true
}
