package tui

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"

	"argus-code/internal/permissions"
	"argus-code/internal/tools"
)

const (
	reset   = "\x1b[0m"
	bold    = "\x1b[1m"
	dim     = "\x1b[2m"
	red     = "\x1b[31m"
	green   = "\x1b[32m"
	yellow  = "\x1b[33m"
	blue    = "\x1b[34m"
	magenta = "\x1b[35m"
	cyan    = "\x1b[36m"
	gray    = "\x1b[90m"
)

type Terminal struct {
	out       *os.File
	in        *bufio.Reader
	mu        sync.Mutex
	streaming bool
	color     bool
}

func NewTerminal() *Terminal {
	return &Terminal{out: os.Stdout, in: bufio.NewReader(os.Stdin), color: true}
}

func (t *Terminal) Print(s string) { t.out.WriteString(s) }

func (t *Terminal) Banner(name, version, model, mode string) {
	t.Printf("\n%s%s %s%s\n", bold, name, version, reset)
	t.Printf("%smodel %s · mode %s · type /help · ! shell · @file%s\n\n", gray, model, mode, reset)
}

func (t *Terminal) Printf(format string, a ...any) { fmt.Fprintf(t.out, format, a...) }

func (t *Terminal) Thinking(s string) {
	t.Printf("%s%s%s", dim, s, reset)
}

func (t *Terminal) StreamText(s string) {
	t.mu.Lock()
	t.streaming = true
	t.mu.Unlock()
	t.out.WriteString(s)
}

func (t *Terminal) endStream() {
	t.mu.Lock()
	if t.streaming {
		t.out.WriteString("\n")
		t.streaming = false
	}
	t.mu.Unlock()
}

func (t *Terminal) ToolStart(name, input string) {
	t.endStream()
	t.Printf("%s%s▸ %s%s %s%s%s\n", dim, cyan, name, reset, gray, truncate(input, 120), reset)
}

func (t *Terminal) ToolResult(name string, res tools.Result) {
	color := gray
	if res.IsError {
		color = red
	}
	body := strings.TrimSpace(res.Content)
	if body == "" {
		body = "(no output)"
	}
	lines := strings.Split(body, "\n")
	if len(lines) > 12 {
		lines = append(lines[:12], "...")
	}
	t.Printf("%s%s%s\n", color, strings.Join(lines, "\n"), reset)
}

func (t *Terminal) Notice(s string) {
	t.endStream()
	t.Printf("%s%s%s\n", gray, s, reset)
}

func (t *Terminal) AskPermission(a permissions.Action) permissions.Decision {
	t.endStream()
	desc := a.Tool
	if a.Command != "" {
		desc = a.Tool + ": " + a.Command
	} else if a.Path != "" {
		desc = a.Tool + ": " + a.Path
	}
	t.Printf("%s%s? permission: %s%s [y]es / [n]o / [a]lways: ", yellow, bold, desc, reset)
	line, _ := t.in.ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return permissions.Allow
	case "a", "always":
		return permissions.Allow
	default:
		return permissions.Deny
	}
}

func (t *Terminal) ReadLine(prompt string) (string, error) {
	t.endStream()
	t.Printf("%s%s%s", bold, prompt, reset)
	line, err := t.in.ReadString('\n')
	if err != nil {
		return strings.TrimRight(line, "\r\n"), err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func (t *Terminal) Finish() { t.endStream() }

func RunShell(t *Terminal, dir, cmd string) {
	c := exec.Command("sh", "-c", cmd)
	c.Dir = dir
	c.Stdout = os.Stdout
	c.Stderr = os.Stderr
	c.Stdin = os.Stdin
	_ = c.Run()
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
