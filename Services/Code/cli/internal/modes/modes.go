package modes

import "strings"

type Mode string

const (
	Plan  Mode = "plan"
	Build Mode = "build"
	Auto  Mode = "auto"
)

func Parse(s string) Mode {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "plan":
		return Plan
	case "auto":
		return Auto
	default:
		return Build
	}
}

func (m Mode) String() string { return string(m) }

func (m Mode) ReadOnly() bool { return m == Plan }

func (m Mode) AutoApprove() bool { return m == Auto }

func (m Mode) Next() Mode {
	switch m {
	case Plan:
		return Build
	case Build:
		return Auto
	default:
		return Plan
	}
}

func (m Mode) SystemNote() string {
	switch m {
	case Plan:
		return "MODE: PLAN (read-only). Do NOT modify files, run mutating commands, or push. Research and produce a clear plan; ask before proceeding."
	case Auto:
		return "MODE: AUTO (autonomous). Proceed without asking for routine actions, but never exfiltrate secrets, never force-push, never delete outside the workspace, keep changes reversible, and stop to ask on ambiguity or risk."
	default:
		return "MODE: BUILD. Make changes with permission; show diffs; run verification; ask before risky actions."
	}
}
