package bg

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"argus-code/internal/provider"
	"argus-code/internal/session"
)

type Status struct {
	ID         string                `json:"id"`
	CWD        string                `json:"cwd"`
	Mode       string                `json:"mode"`
	Model      string                `json:"model"`
	Messages   int                   `json:"messages"`
	LastRole   string                `json:"last_role,omitempty"`
	LastText   string                `json:"last_text,omitempty"`
	RunStatus  string                `json:"run_status"`
	PID        int                   `json:"pid,omitempty"`
	RunError   string                `json:"run_error,omitempty"`
	RunUpdated string                `json:"run_updated,omitempty"`
	Pending    int                   `json:"pending"`
	Inbox      []session.BGInboxItem `json:"inbox,omitempty"`
	Alive      bool                  `json:"alive"`
}

func Start(dir, prompt, model, mode string) (string, error) {
	if dir == "" {
		dir, _ = os.Getwd()
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	s, err := session.New(abs, model, mode)
	if err != nil {
		return "", err
	}
	id := s.Header.ID
	if strings.TrimSpace(prompt) != "" {
		if _, err := session.EnqueueBGPrompt(id, prompt); err != nil {
			return "", err
		}
	}
	if err := session.SetBGRun(id, 0, "queued", ""); err != nil {
		return "", err
	}
	if err := spawnRun(id, abs, model, mode); err != nil {
		_ = session.SetBGRun(id, 0, "error", err.Error())
		return "", err
	}
	return id, nil
}

func spawnRun(id, dir, model, mode string) error {
	exe, err := os.Executable()
	if err != nil {
		exe = "argus"
	}
	args := []string{"agent", "run", "--session", id, "--dir", dir}
	if model != "" {
		args = append(args, "--model", model)
	}
	if mode != "" {
		args = append(args, "--mode", mode)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	logPath := logFile(id)
	logDir := filepath.Dir(logPath)
	_ = os.MkdirAll(logDir, 0o755)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		devNull, _ := os.OpenFile(os.DevNull, os.O_RDWR, 0)
		if devNull != nil {
			cmd.Stdout = devNull
			cmd.Stderr = devNull
			cmd.Stdin = devNull
			defer devNull.Close()
		}
	} else {
		cmd.Stdout = f
		cmd.Stderr = f
		cmd.Stdin = nil
		defer f.Close()
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = session.SetBGRun(id, cmd.Process.Pid, "running", "")
	_ = cmd.Process.Release()
	return nil
}

func logFile(id string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = os.TempDir()
	}
	return filepath.Join(home, ".argus", "bg", id+".log")
}

func Send(id, prompt string) error {
	s, err := session.Load(id)
	if err != nil {
		return err
	}
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return fmt.Errorf("prompt is required")
	}
	if _, err := session.EnqueueBGPrompt(id, prompt); err != nil {
		return err
	}
	run, _ := session.GetBGRun(id)
	if shouldSpawn(run) {
		model := s.Header.Model
		mode := s.Header.Mode
		dir := s.Header.CWD
		if dir == "" {
			dir, _ = os.Getwd()
		}
		if err := spawnRun(id, dir, model, mode); err != nil {
			_ = session.SetBGRun(id, 0, "error", err.Error())
			return err
		}
	}
	return nil
}

func shouldSpawn(run session.BGRun) bool {
	status := strings.ToLower(strings.TrimSpace(run.Status))
	switch status {
	case "running", "queued", "stopping":
		return !processAlive(run.PID)
	default:
		return true
	}
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	err = p.Signal(syscall.Signal(0))
	return err == nil
}

func GetStatus(id string) (Status, error) {
	s, err := session.Load(id)
	if err != nil {
		return Status{}, err
	}
	run, _ := session.GetBGRun(id)
	alive := processAlive(run.PID)
	switch strings.ToLower(run.Status) {
	case "running", "queued", "stopping":
		if !alive {
			run.Status = "stale"
			_ = session.SetBGRun(id, run.PID, run.Status, run.Error)
		}
	case "unknown", "":
		if alive {
			run.Status = "running"
		}
	}
	st := Status{
		ID:         s.Header.ID,
		CWD:        s.Header.CWD,
		Mode:       s.Header.Mode,
		Model:      s.Header.Model,
		RunStatus:  run.Status,
		PID:        run.PID,
		RunError:   run.Error,
		RunUpdated: run.Updated,
		Alive:      alive,
	}
	msgs := s.Messages()
	st.Messages = len(msgs)
	if len(msgs) > 0 {
		last := msgs[len(msgs)-1]
		st.LastRole = string(last.Role)
		st.LastText = truncate(last.Text, 200)
	}
	inbox, _ := session.ListBGInbox(id, 20)
	st.Inbox = inbox
	for _, item := range inbox {
		if item.Status == "pending" || item.Status == "running" {
			st.Pending++
		}
	}
	return st, nil
}

func Transcript(id string) (string, error) {
	s, err := session.Load(id)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, m := range s.Messages() {
		role := string(m.Role)
		text := strings.TrimSpace(m.Text)
		if text == "" && len(m.ToolCalls) > 0 {
			names := make([]string, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				names = append(names, tc.Name)
			}
			text = "[tool_calls: " + strings.Join(names, ", ") + "]"
		}
		if text == "" && len(m.ToolResults) > 0 {
			text = fmt.Sprintf("[tool_results: %d]", len(m.ToolResults))
		}
		fmt.Fprintf(&b, "%s: %s\n", role, text)
	}
	return b.String(), nil
}

func Result(id string) (string, error) {
	s, err := session.Load(id)
	if err != nil {
		return "", err
	}
	msgs := s.Messages()
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == provider.RoleAssistant && strings.TrimSpace(msgs[i].Text) != "" {
			return msgs[i].Text, nil
		}
	}
	return "", nil
}

func List() ([]Status, error) {
	infos, err := session.List("")
	if err != nil {
		return nil, err
	}
	out := make([]Status, 0, len(infos))
	for _, in := range infos {
		run, _ := session.GetBGRun(in.ID)
		if run.Status == "" || run.Status == "unknown" {
			continue
		}
		st, err := GetStatus(in.ID)
		if err != nil {
			continue
		}
		out = append(out, st)
	}
	return out, nil
}

func Stop(id string) error {
	s, err := session.Load(id)
	if err != nil {
		return err
	}
	run, _ := session.GetBGRun(id)
	_ = session.SetBGRun(id, run.PID, "stopping", "")
	if run.PID > 0 && processAlive(run.PID) {
		_ = syscall.Kill(-run.PID, syscall.SIGTERM)
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if !processAlive(run.PID) {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		if processAlive(run.PID) {
			_ = syscall.Kill(-run.PID, syscall.SIGKILL)
		}
	}
	_ = session.SetBGRun(id, run.PID, "stopped", "")
	_ = s.AppendMessage(provider.Message{Role: provider.RoleSystem, Text: "[stopped by user]"})
	return nil
}

func Wait(id string, timeout time.Duration, poll time.Duration) (Status, error) {
	if poll <= 0 {
		poll = 500 * time.Millisecond
	}
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	for {
		st, err := GetStatus(id)
		if err != nil {
			return Status{}, err
		}
		if doneStatus(st.RunStatus) && st.Pending == 0 {
			return st, nil
		}
		if !deadline.IsZero() && time.Now().After(deadline) {
			return st, fmt.Errorf("timeout waiting for %s (status=%s)", id, st.RunStatus)
		}
		time.Sleep(poll)
	}
}

func doneStatus(status string) bool {
	switch strings.ToLower(status) {
	case "done", "stopped", "error", "stale":
		return true
	default:
		return false
	}
}

func Monitor(ctx context.Context, id string, poll time.Duration, fn func(Status)) (Status, error) {
	if poll <= 0 {
		poll = 1 * time.Second
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	var last string
	for {
		st, err := GetStatus(id)
		if err != nil {
			return Status{}, err
		}
		summary := monitorSummary(st)
		if summary != last {
			if fn != nil {
				fn(st)
			}
			last = summary
		}
		if doneStatus(st.RunStatus) && st.Pending == 0 {
			return st, nil
		}
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-ticker.C:
		}
	}
}

func monitorSummary(st Status) string {
	return strings.Join([]string{st.RunStatus, strconv.Itoa(st.Messages), strconv.Itoa(st.Pending), st.LastRole, st.LastText, st.RunError}, "|")
}

func LogPath(id string) string { return logFile(id) }

func JSON(v any) string { b, _ := json.MarshalIndent(v, "", "  "); return string(b) }

func truncate(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if len(s) > n {
		return s[:n] + "..."
	}
	return s
}
