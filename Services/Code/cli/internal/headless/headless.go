package headless

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"argus-code/internal/app"
	"argus-code/internal/permissions"
	"argus-code/internal/tools"
)

type Printer struct {
	format         string
	w              io.Writer
	approveActions bool
}

func New(format string, approveActions bool) *Printer {
	if format == "" {
		format = "text"
	}
	return &Printer{format: format, w: os.Stdout, approveActions: approveActions}
}

func (p *Printer) Thinking(s string) {
}
func (p *Printer) StreamText(s string) {
	if p.format == "text" {
		fmt.Fprint(p.w, s)
	}
}
func (p *Printer) ToolStart(name, input string) {
	if p.format == "text" {
		fmt.Fprintf(os.Stderr, "▸ %s %s\n", name, truncate(input, 120))
	}
}
func (p *Printer) ToolResult(name string, res tools.Result) {}
func (p *Printer) Notice(s string)                          { fmt.Fprintf(os.Stderr, "%s\n", s) }
func (p *Printer) AskPermission(a permissions.Action) permissions.Decision {
	// The desktop host has already presented one scoped approval card before it
	// starts a bundled coding run. Standalone headless invocations retain the
	// safe default of denying mutation requests.
	if p.approveActions {
		return permissions.Allow
	}
	return permissions.Deny
}

func Run(opts app.Options, prompt string, format string) error {
	p := New(format, opts.ApproveActions)
	a, err := app.New(opts, p, true)
	if err != nil {
		return err
	}
	input := prompt
	if strings.TrimSpace(input) == "" {
		data, _ := io.ReadAll(os.Stdin)
		input = string(data)
	}
	out, err := a.Process(context.Background(), strings.TrimSpace(input))
	if err != nil {
		return err
	}
	if format == "json" {
		in, outTok := a.Usage()
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"result": out, "tokens_in": in, "tokens_out": outTok, "model": a.Model, "mode": a.Mode.String()})
	} else {
		fmt.Fprintln(os.Stdout, "")
	}
	return nil
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
