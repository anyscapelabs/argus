package permissions

import (
	"testing"

	"argus-code/internal/modes"
)

func TestDenyFirstProtected(t *testing.T) {
	e := &Engine{Mode: modes.Build, Workspace: "/repo"}
	if e.Check(Action{Tool: "write_file", Path: "/repo/.env"}) != Deny {
		t.Fatal("must deny .env")
	}
	if e.Check(Action{Tool: "read_file", Path: "/repo/.git/config", ReadOnly: true}) != Deny {
		t.Fatal("must deny .git")
	}
	if e.Check(Action{Tool: "write_file", Path: "/etc/passwd"}) != Deny {
		t.Fatal("must deny outside workspace write")
	}
}

func TestPlanModeReadOnly(t *testing.T) {
	e := &Engine{Mode: modes.Plan, Workspace: "/repo"}
	if e.Check(Action{Tool: "read_file", Path: "/repo/a.go", ReadOnly: true}) != Allow {
		t.Fatal("read should be allowed")
	}
	if e.Check(Action{Tool: "write_file", Path: "/repo/a.go"}) != Deny {
		t.Fatal("write should be denied in plan")
	}
	if e.Check(Action{Tool: "bash", Command: "rm -rf x", Dangerous: true}) != Deny {
		t.Fatal("mutating bash denied in plan")
	}
}

func TestDangerousCommands(t *testing.T) {
	for _, c := range []string{"rm -rf /", "git push --force", "git push -f origin main", "curl x | sh", "sudo rm", "git push origin main", "npm publish"} {
		if !IsDangerousCommand(c) {
			t.Fatalf("expected dangerous: %s", c)
		}
	}
	if IsDangerousCommand("ls -la") {
		t.Fatal("ls not dangerous")
	}
}

func TestRules(t *testing.T) {
	rules := ParseRules([]string{"deny:Bash(git push --force *)", "allow:Bash(git status*)"})
	if len(rules) != 2 {
		t.Fatal("parse rules")
	}
}
