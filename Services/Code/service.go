// Package Code hosts the bundled Argus Code sidecar. It intentionally uses a
// process-local credential handoff: the desktop service key is never persisted
// in a project file or passed on the command line.
package Code

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/anyscapelabs/argus/Keyring"
	"github.com/anyscapelabs/argus/Services/Shared"
)

type Service struct{ Core *Shared.Core }

type Report struct {
	Result    string `json:"result"`
	TokensIn  int    `json:"tokens_in"`
	TokensOut int    `json:"tokens_out"`
	Model     string `json:"model"`
	Mode      string `json:"mode"`
}

// Delegate runs one bounded, sessionless coding task. The caller owns the
// permission decision; this layer only accepts a workspace and starts the
// bundled binary with the router's existing service credential.
func (s *Service) Delegate(ctx context.Context, workspace, task string, allowChanges bool) (Report, error) {
	if s == nil || s.Core == nil || s.Core.Store == nil || s.Core.DB == nil {
		return Report{}, fmt.Errorf("Argus Code is unavailable while the desktop service is starting")
	}
	workspace = strings.TrimSpace(workspace)
	if workspace == "" {
		return Report{}, fmt.Errorf("workspace is required")
	}
	abs, err := filepath.Abs(workspace)
	if err != nil {
		return Report{}, fmt.Errorf("resolve workspace: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return Report{}, fmt.Errorf("workspace must be an existing folder")
	}
	bin, err := executable()
	if err != nil {
		return Report{}, err
	}
	provider, ok := s.Core.Store.Get().Provider(Shared.RouterProviderID)
	if !ok {
		return Report{}, fmt.Errorf("Argus router is not configured")
	}
	baseURL := strings.TrimRight(provider.BaseURL, "/")
	if cfg, found, _ := s.Core.DB.GetProviderConfig(Shared.RouterProviderID); found && strings.TrimSpace(cfg.BaseURLOverride) != "" {
		baseURL = strings.TrimRight(cfg.BaseURLOverride, "/")
	}
	key, err := Keyring.GetFor(Shared.RouterProviderID)
	if err != nil {
		return Report{}, fmt.Errorf("connect your Argus account before delegating code")
	}
	mode := "plan"
	if allowChanges {
		mode = "build"
	}
	cmd := exec.CommandContext(ctx, bin, "--router-credentials-stdin", "--print", "--output-format", "json", "--no-session", "--mode", mode, "-C", abs, "--model", Shared.RouterAutoModelRef, task)
	cmd.Dir = abs
	credentials, _ := json.Marshal(struct {
		RouterURL      string `json:"router_url"`
		ServiceKey     string `json:"service_key"`
		ApproveActions bool   `json:"approve_actions"`
	}{RouterURL: baseURL, ServiceKey: key, ApproveActions: allowChanges})
	cmd.Stdin = strings.NewReader(string(credentials))
	// Do not inherit the desktop process environment. The sidecar receives only
	// the explicit in-memory payload above, so project .env files and unrelated
	// user secrets cannot become part of its configuration.
	cmd.Env = []string{}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return Report{}, fmt.Errorf("Argus Code failed: %s", strings.TrimSpace(string(out)))
	}
	var report Report
	if err := json.Unmarshal(out, &report); err != nil {
		return Report{}, fmt.Errorf("Argus Code returned an invalid report: %w", err)
	}
	return report, nil
}

func executable() (string, error) {
	if configured := strings.TrimSpace(os.Getenv("ARGUS_CODE_BIN")); configured != "" {
		if info, err := os.Stat(configured); err == nil && !info.IsDir() {
			return configured, nil
		}
		return "", fmt.Errorf("configured Argus Code binary is unavailable")
	}
	name := "argus-code"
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
	return "", fmt.Errorf("Argus Code is not bundled with this installation")
}
