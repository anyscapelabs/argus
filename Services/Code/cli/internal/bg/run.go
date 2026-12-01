package bg

import (
	"context"
	"os"
	"strings"
	"time"

	"argus-code/internal/app"
	"argus-code/internal/modes"
	"argus-code/internal/provider"
	"argus-code/internal/session"
)

func RunSession(ctx context.Context, id, dir, model, mode string) (err error) {
	s, err := session.Load(id)
	if err != nil {
		return err
	}
	if dir == "" {
		dir = s.Header.CWD
	}
	if dir == "" {
		dir, _ = os.Getwd()
	}
	if model == "" {
		model = s.Header.Model
	}
	if mode == "" {
		mode = s.Header.Mode
	}
	_ = session.SetBGRun(id, os.Getpid(), "running", "")
	defer func() {
		cur, _ := session.GetBGRun(id)
		status := strings.ToLower(strings.TrimSpace(cur.Status))
		if err != nil {
			if status != "stopped" && status != "stopping" {
				_ = session.SetBGRun(id, os.Getpid(), "error", err.Error())
			}
			return
		}
		if status == "stopped" || status == "stopping" {
			_ = session.SetBGRun(id, os.Getpid(), "stopped", "")
			return
		}
		_ = session.SetBGRun(id, os.Getpid(), "done", "")
	}()

	a, err := app.New(app.Options{Workspace: dir, Model: model, Mode: modes.Parse(mode)}, nil, true)
	if err != nil {
		return err
	}
	a.Session = s
	a.LoadMessages(s.Messages())

	for {
		if ctx.Err() != nil {
			_ = session.SetBGRun(id, os.Getpid(), "stopped", ctx.Err().Error())
			return nil
		}
		run, _ := session.GetBGRun(id)
		if strings.ToLower(run.Status) == "stopping" {
			_ = session.SetBGRun(id, os.Getpid(), "stopped", "")
			return nil
		}

		item, ok, err := session.ClaimNextBGPrompt(id)
		if err != nil {
			return err
		}
		if !ok {
			pending, err := session.HasPendingBGPrompt(id)
			if err != nil {
				return err
			}
			if pending {
				continue
			}
			return nil
		}

		_ = session.SetBGRun(id, os.Getpid(), "running", "")
		_, procErr := a.Process(ctx, item.Prompt)
		if procErr != nil {
			_ = session.FinishBGPrompt(item.ID, "error", "", procErr.Error())
			if ctx.Err() != nil {
				_ = session.SetBGRun(id, os.Getpid(), "stopped", ctx.Err().Error())
				return nil
			}
			_ = session.SetBGRun(id, os.Getpid(), "error", procErr.Error())
			if isFatalBGError(procErr) {
				return procErr
			}
			continue
		}

		result, _ := lastAssistantText(a.Session.Messages())
		_ = session.FinishBGPrompt(item.ID, "done", truncate(result, 4000), "")
	}
}

func lastAssistantText(msgs []provider.Message) (string, bool) {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == provider.RoleAssistant && strings.TrimSpace(msgs[i].Text) != "" {
			return msgs[i].Text, true
		}
	}
	return "", false
}

func isFatalBGError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not found in providers.json") || strings.Contains(msg, "no models configured")
}

func DrainAndRun(ctx context.Context, id, dir, model, mode string, idleTimeout time.Duration) error {
	if idleTimeout <= 0 {
		idleTimeout = 30 * time.Second
	}
	for {
		if err := RunSession(ctx, id, dir, model, mode); err != nil {
			return err
		}
		deadline := time.Now().Add(idleTimeout)
		for time.Now().Before(deadline) {
			pending, err := session.HasPendingBGPrompt(id)
			if err != nil {
				return err
			}
			if pending {
				break
			}
			run, _ := session.GetBGRun(id)
			if strings.ToLower(run.Status) == "stopping" {
				_ = session.SetBGRun(id, os.Getpid(), "stopped", "")
				return nil
			}
			time.Sleep(300 * time.Millisecond)
		}
		pending, _ := session.HasPendingBGPrompt(id)
		if pending {
			continue
		}
		_ = session.SetBGRun(id, os.Getpid(), "idle", "")
		return nil
	}
}
