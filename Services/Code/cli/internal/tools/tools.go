package tools

import (
	"context"
	"encoding/json"

	"argus-code/internal/modes"
	"argus-code/internal/permissions"
	"argus-code/internal/provider"
)

type Result struct {
	Content string `json:"content"`
	IsError bool   `json:"is_error,omitempty"`
}

type Context struct {
	Workspace   string
	Mode        modes.Mode
	ExtraDirs   []string
	Permissions *permissions.Engine
	Ask         func(permissions.Action) permissions.Decision
	Notice      func(string)
	Relevance   RelevanceStore
	Memory      MemoryStore
	Todo        *TodoList
	Provider    provider.Provider
	Model       string
	// RouterURL and ServiceKey come from the desktop host's in-memory launch
	// payload. Web search sends this same service key to the Argus router; it
	// never reads a third-party key from the environment.
	RouterURL  string
	ServiceKey string
}

type RelevanceStore interface {
	AddPreference(text, category, scope, source string) error
}

type Preference struct {
	ID         string  `json:"id"`
	Text       string  `json:"text"`
	Category   string  `json:"category"`
	Scope      string  `json:"scope"`
	Source     string  `json:"source"`
	Confidence float64 `json:"confidence"`
	Pinned     bool    `json:"pinned"`
}

type MemoryStore interface {
	Note(text string) error
	ReadProject() string
}

type TodoList struct {
	Items []TodoItem
}

type TodoItem struct {
	Content string `json:"content"`
	Status  string `json:"status"`
}

type Tool interface {
	Name() string
	Description() string
	Schema() json.RawMessage
	ReadOnly() bool
	Dangerous() bool
	Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error)
}

type Registry struct {
	tools map[string]Tool
}

func NewRegistry() *Registry { return &Registry{tools: map[string]Tool{}} }

func (r *Registry) Register(t Tool) { r.tools[t.Name()] = t }

func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

func (r *Registry) All() []Tool {
	out := make([]Tool, 0, len(r.tools))
	for _, t := range r.tools {
		out = append(out, t)
	}
	return out
}

func (r *Registry) Schemas() []provider.ToolSchema {
	out := make([]provider.ToolSchema, 0, len(r.tools))
	for _, t := range r.All() {
		out = append(out, provider.ToolSchema{Name: t.Name(), Description: t.Description(), InputSchema: t.Schema()})
	}
	return out
}

func DefaultRegistry() *Registry {
	r := NewRegistry()
	r.Register(ReadFile{})
	r.Register(WriteFile{})
	r.Register(EditFile{})
	r.Register(DeleteFile{})
	r.Register(Glob{})
	r.Register(Grep{})
	r.Register(ListDir{})
	r.Register(Bash{})
	r.Register(TodoWrite{})
	r.Register(Think{})
	r.Register(RelevanceTool{})
	r.Register(MemoryTool{})
	r.Register(GitTool{})
	r.Register(GitHubTool{})
	r.Register(WebSearch{})
	r.Register(WebFetch{})
	return r
}
