package bg

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"argus-code/internal/provider"
	"argus-code/internal/session"
)

func TestSendEnqueuesAndStatus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ARGUS_HOME", filepath.Join(home, ".argus"))
	dir := t.TempDir()

	s, err := session.New(dir, "test-model", "build")
	if err != nil {
		t.Fatal(err)
	}
	if err := session.SetBGRun(s.Header.ID, 0, "idle", ""); err != nil {
		t.Fatal(err)
	}
	if err := Send(s.Header.ID, "hello background"); err != nil {
		t.Fatal(err)
	}
	st, err := GetStatus(s.Header.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Pending != 1 {
		t.Fatalf("pending=%d", st.Pending)
	}
	if len(st.Inbox) == 0 || st.Inbox[0].Prompt != "hello background" {
		t.Fatalf("inbox=%+v", st.Inbox)
	}
}

func TestRunSessionProcessesInbox(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ARGUS_HOME", filepath.Join(home, ".argus"))
	t.Setenv("ARGUS_MODEL", "mock/test")
	t.Setenv("ARGUS_PROVIDERS_CONFIG", writeMockProviders(t, home))
	dir := t.TempDir()

	s, err := session.New(dir, "mock/test", "plan")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.EnqueueBGPrompt(s.Header.ID, "say hi"); err != nil {
		t.Fatal(err)
	}
	if err := RunSession(context.Background(), s.Header.ID, dir, "mock/test", "plan"); err != nil {
		t.Fatal(err)
	}
	st, err := GetStatus(s.Header.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.RunStatus != "done" && st.RunStatus != "idle" {
		t.Fatalf("run_status=%s", st.RunStatus)
	}
	got, err := Result(s.Header.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(got) == "" {
		t.Fatalf("expected assistant result, got empty")
	}
}

func TestShouldSpawn(t *testing.T) {
	if !shouldSpawn(session.BGRun{Status: "done"}) {
		t.Fatal("done should spawn")
	}
	if !shouldSpawn(session.BGRun{Status: "stopping", PID: 999999}) {
		t.Fatal("stale stopping should spawn")
	}
	if shouldSpawn(session.BGRun{Status: "running", PID: os.Getpid()}) {
		t.Fatal("running alive should not spawn")
	}
}

func writeMockProviders(t *testing.T, home string) string {
	t.Helper()
	p := filepath.Join(home, "providers.json")
	content := `{"version":1,"default_model":"mock/test","models":[{"id":"test","provider":"mock","api_key":"x"}]}`
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

var _ = provider.Message{}
