package app

import (
	"context"
	"io"
	"os"
	"strings"

	"argus-code/internal/tui"
)

func (a *App) REPL(ctx context.Context, term *tui.Terminal) error {
	term.Banner(ProductName, Version, a.Model, a.Mode.String())
	for {
		line, err := term.ReadLine("> ")
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "!") {
			tui.RunShell(term, a.Workspace, strings.TrimSpace(strings.TrimPrefix(line, "!")))
			continue
		}
		out, err := a.Process(ctx, line)
		term.Finish()
		if err != nil {
			term.Printf("error: %v\n", err)
		}
		if out == "__quit__" {
			return nil
		}
		if out != "" {
			term.Printf("%s\n", out)
		}
	}
}

func (a *App) Terminal() *tui.Terminal { return tui.NewTerminal() }

func init() { _ = os.Stdin }
