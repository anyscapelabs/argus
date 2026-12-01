package subagent

import (
	"strings"
	"sync"

	"argus-code/internal/permissions"
	"argus-code/internal/tools"
)

type recUI struct {
	mu  *sync.Mutex
	rec *Record
}

func (u *recUI) Thinking(s string) {
	u.mu.Lock()
	u.rec.Events = append(u.rec.Events, "[thinking] "+truncate(s, 200))
	u.mu.Unlock()
}
func (u *recUI) StreamText(s string) {
	u.mu.Lock()
	u.rec.Output += s
	u.mu.Unlock()
}
func (u *recUI) ToolStart(name, input string) {
	u.mu.Lock()
	u.rec.Events = append(u.rec.Events, "▸ "+name+" "+truncate(input, 100))
	u.mu.Unlock()
}
func (u *recUI) ToolResult(name string, res tools.Result) {
	u.mu.Lock()
	body := truncate(strings.TrimSpace(res.Content), 200)
	u.rec.Events = append(u.rec.Events, "  "+body)
	u.mu.Unlock()
}
func (u *recUI) Notice(s string) {
	u.mu.Lock()
	u.rec.Events = append(u.rec.Events, s)
	u.mu.Unlock()
}
func (u *recUI) AskPermission(a permissions.Action) permissions.Decision { return permissions.Deny }

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
