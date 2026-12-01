package git

import (
	"context"
	"os"
	"os/exec"
	"strings"
)

func GHAvailable() bool {
	_, err := exec.LookPath("gh")
	return err == nil
}

func GHAuthStatus(ctx context.Context) (string, error) {
	if !GHAvailable() {
		return "gh CLI not installed", nil
	}
	cmd := exec.CommandContext(ctx, "gh", "auth", "status")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func CreatePR(ctx context.Context, dir, title, body string, draft bool) (string, error) {
	if GHAvailable() {
		args := []string{"pr", "create", "--title", title, "--body", body}
		if draft {
			args = append(args, "--draft")
		}
		cmd := exec.CommandContext(ctx, "gh", args...)
		cmd.Dir = dir
		if token := ghToken(); token != "" {
			cmd.Env = append(os.Environ(), "GH_TOKEN="+token, "GITHUB_TOKEN="+token)
		}
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	return "", errGHMissing
}

func ghToken() string {
	for _, k := range []string{"GITHUB_TOKEN", "GH_TOKEN"} {
		if v := os.Getenv(k); v != "" {
			return v
		}
	}
	return ""
}

var errGHMissing = &ghError{"gh CLI not installed and no go-github fallback configured"}

type ghError struct{ msg string }

func (e *ghError) Error() string { return e.msg }
