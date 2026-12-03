package Browser

// task is the opt-in, model-driven path: instead of the deterministic verb
// loop, a bundled sidecar runs a whole goal (browser-use) against the same
// Chrome. It is deliberately separate from Run: the verb loop reads the
// accessibility tree and gates irreversible actions, while an autonomous
// sidecar cannot be gated mid-step, so the caller must obtain one approval for
// the run before starting it.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	// taskTimeout bounds one autonomous run. The sidecar drives a real page and
	// may take a while, but not forever.
	taskTimeout = 5 * time.Minute
	taskBinary  = "argus-browser"
)

// TaskReport is the sidecar's single JSON answer.
type TaskReport struct {
	Result string `json:"result"`
	Steps  int    `json:"steps"`
	Error  string `json:"error"`
}

// TaskCredentials are the router details the sidecar needs to run its model.
// They are handed over in memory and never written to disk or passed on the
// command line.
type TaskCredentials struct {
	RouterURL string
	APIKey    string
	Model     string
}

// TaskAvailable reports whether the sidecar is bundled. The tool is offered only
// when this is true, so a build without the binary never advertises a tool that
// cannot run.
func TaskAvailable() bool {
	_, err := taskExecutable()
	return err == nil
}

// TaskAvailable reports whether the sidecar is present for this build.
func (s *Service) TaskAvailable() bool { return TaskAvailable() }

// Task runs one goal in the sidecar against the current browser endpoint. The
// caller owns the approval decision; this layer only starts the process.
func (s *Service) Task(ctx context.Context, task string, creds TaskCredentials) (TaskReport, error) {
	task = strings.TrimSpace(task)
	if task == "" {
		return TaskReport{}, errors.New("browser task: the goal is empty")
	}
	bin, err := taskExecutable()
	if err != nil {
		return TaskReport{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, taskTimeout)
	defer cancel()

	// The sidecar drives an existing Chrome over CDP. If the agent has not
	// opened a browser yet, start the same instance the verb loop uses instead
	// of letting browser-use download and manage its own Chromium (which the
	// PyInstaller bundle cannot ship). This keeps one browser, one profile.
	cdpURL := s.cdpEndpoint()
	if cdpURL == "" {
		if inst, err := s.session(ctx); err == nil {
			cdpURL = inst.baseURL
		}
	}
	payload := struct {
		Task      string `json:"task"`
		CDPURL    string `json:"cdp_url,omitempty"`
		RouterURL string `json:"router_url"`
		APIKey    string `json:"api_key"`
		Model     string `json:"model"`
	}{Task: task, CDPURL: cdpURL, RouterURL: creds.RouterURL, APIKey: creds.APIKey, Model: creds.Model}
	body, err := json.Marshal(payload)
	if err != nil {
		return TaskReport{}, err
	}

	cmd := exec.CommandContext(ctx, bin, "--json")
	// Do not inherit the desktop environment: the sidecar gets only this task
	// and the CDP endpoint, so unrelated secrets cannot leak into it. HOME is
	// kept so the model cache has somewhere to live.
	cmd.Env = []string{}
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Env = append(cmd.Env, "HOME="+home)
	}
	if tmp := os.TempDir(); tmp != "" {
		cmd.Env = append(cmd.Env, "TMPDIR="+tmp)
	}
	cmd.Stdin = bytes.NewReader(body)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return TaskReport{}, fmt.Errorf("browser task failed: %s", strings.TrimSpace(string(out)))
	}
	var report TaskReport
	if err := json.Unmarshal(lastJSONObject(out), &report); err != nil {
		return TaskReport{}, fmt.Errorf("browser task returned an invalid report: %w", err)
	}
	if report.Error != "" {
		return report, errors.New(report.Error)
	}
	return report, nil
}

// cdpEndpoint is the HTTP debug address of the live browser, empty when none.
func (s *Service) cdpEndpoint() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.instance == nil || !s.instance.running() {
		return ""
	}
	return s.instance.baseURL
}

func taskExecutable() (string, error) {
	if configured := strings.TrimSpace(os.Getenv("ARGUS_BROWSER_BIN")); configured != "" {
		if info, err := os.Stat(configured); err == nil && !info.IsDir() {
			return configured, nil
		}
		return "", errors.New("configured Argus Browser binary is unavailable")
	}
	name := taskBinary
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if self, err := os.Executable(); err == nil {
		dir := filepath.Dir(self)
		candidates := []string{filepath.Join(dir, name), filepath.Join(dir, "..", "Resources", name)}
		for _, candidate := range candidates {
			if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
				return candidate, nil
			}
		}
	}
	if found, err := exec.LookPath(name); err == nil {
		return found, nil
	}
	return "", errors.New("Argus Browser is not bundled with this installation")
}

// lastJSONObject returns the last {...} span in out, so a sidecar that logs
// progress lines before its report still parses.
func lastJSONObject(out []byte) []byte {
	text := string(out)
	end := strings.LastIndex(text, "}")
	if end < 0 {
		return out
	}
	start := strings.LastIndex(text[:end], "{")
	if start < 0 {
		return out
	}
	return []byte(text[start : end+1])
}
