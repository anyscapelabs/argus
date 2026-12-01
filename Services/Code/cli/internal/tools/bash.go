package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"

	"argus-code/internal/permissions"
	"argus-code/internal/secrets"
)

const maxOutput = 30000

type Bash struct{}

func (Bash) Name() string { return "bash" }
func (Bash) Description() string {
	return "Run a shell command in the workspace. Captures stdout/stderr. Use for builds, tests, git, etc."
}
func (Bash) ReadOnly() bool  { return false }
func (Bash) Dangerous() bool { return true }
func (Bash) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"command":{"type":"string"},"timeout_ms":{"type":"integer"}},"required":["command"]}`)
}

func (Bash) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	var args struct {
		Command   string `json:"command"`
		TimeoutMs int    `json:"timeout_ms"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	cmdStr := strings.TrimSpace(args.Command)
	if cmdStr == "" {
		return Result{Content: "empty command", IsError: true}, nil
	}
	if tc.Mode.ReadOnly() {
		if !readOnlyCommand(cmdStr) {
			return Result{Content: "read-only mode: command not allowed", IsError: true}, nil
		}
	}
	if permissions.IsForbiddenCommand(cmdStr) {
		return Result{Content: "forbidden command (force-push/destructive/sudo/secret/exfil); blocked", IsError: true}, nil
	}
	if referencesProtectedPath(cmdStr) {
		return Result{Content: "blocked: command references a protected/secret path", IsError: true}, nil
	}
	if escapesWorkspace(cmdStr, tc.Workspace) {
		return Result{Content: "blocked: command escapes workspace", IsError: true}, nil
	}
	if isRawGitPush(cmdStr) {
		return Result{Content: "raw git push in shell is blocked; use the git tool or /push (safe: no force, protected-branch + secret checks)", IsError: true}, nil
	}
	dangerous := permissions.IsDangerousCommand(cmdStr)
	if !allowed(tc, permissions.Action{Tool: "bash", Command: cmdStr, Dangerous: dangerous}) {
		return Result{Content: "permission denied", IsError: true}, nil
	}
	if secrets.ContainsSecret(cmdStr) {
		return Result{Content: "refusing to run command containing a secret", IsError: true}, nil
	}
	timeout := time.Duration(args.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "sh", "-c", cmdStr)
	cmd.Dir = tc.Workspace
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	var b strings.Builder
	if stdout.Len() > 0 {
		b.WriteString(stdout.String())
	}
	if stderr.Len() > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(stderr.String())
	}
	out := secrets.Redact(b.String())
	if len(out) > maxOutput {
		out = out[:maxOutput] + "\n...[truncated]"
	}
	if cctx.Err() == context.DeadlineExceeded {
		return Result{Content: out + "\n[timeout]", IsError: true}, nil
	}
	if err != nil {
		return Result{Content: out + "\n[exit error] " + err.Error(), IsError: true}, nil
	}
	return Result{Content: out}, nil
}

func escapesWorkspace(cmd, workspace string) bool {
	low := cmd
	if strings.Contains(low, "cd /") || strings.Contains(low, "cd / ") || strings.HasPrefix(strings.TrimSpace(low), "cd /") {
		return true
	}
	if strings.Contains(low, "cd ..") {
		return true
	}
	for _, tok := range strings.Fields(low) {
		if !strings.HasPrefix(tok, "/") {
			continue
		}
		if strings.HasPrefix(tok, workspace+"/") || tok == workspace {
			continue
		}
		if strings.HasPrefix(tok, "/tmp") || strings.HasPrefix(tok, "/dev/null") || strings.HasPrefix(tok, "/dev/std") {
			continue
		}
		if strings.HasPrefix(tok, "/") && (strings.Contains(low, ">"+tok) || strings.Contains(low, " "+tok) || strings.HasPrefix(tok, "/etc") || strings.HasPrefix(tok, "/usr") || strings.HasPrefix(tok, "/home") || strings.HasPrefix(tok, "/root")) {
			return true
		}
	}
	return false
}

func isRawGitPush(cmd string) bool {
	low := strings.ToLower(strings.TrimSpace(cmd))
	if !strings.HasPrefix(low, "git push") && !strings.Contains(low, " git push") {
		return false
	}
	return true
}

func referencesProtectedPath(cmd string) bool {
	for _, tok := range strings.FieldsFunc(cmd, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '"' || r == '\'' || r == '=' || r == ';' || r == '|' || r == '&'
	}) {
		if secrets.IsProtectedPath(tok) {
			return true
		}
	}
	return false
}

func readOnlyCommand(cmd string) bool {
	trimmed := strings.TrimSpace(cmd)
	for _, prefix := range []string{"ls", "cat", "head", "tail", "grep", "rg", "find", "pwd", "echo", "wc", "stat", "file", "git status", "git diff", "git log", "git show", "git branch", "git remote", "tree", "true"} {
		if trimmed == prefix || strings.HasPrefix(trimmed, prefix+" ") || strings.HasPrefix(trimmed, prefix+"\t") {
			if strings.Contains(trimmed, ">") || strings.Contains(trimmed, "|") || strings.Contains(trimmed, "&&") || strings.Contains(trimmed, ";") {
				return false
			}
			return true
		}
	}
	return false
}
