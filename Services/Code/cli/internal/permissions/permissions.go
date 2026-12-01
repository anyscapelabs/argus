package permissions

import (
	"path/filepath"
	"regexp"
	"strings"

	"argus-code/internal/modes"
	"argus-code/internal/secrets"
)

type Decision string

const (
	Allow Decision = "allow"
	Ask   Decision = "ask"
	Deny  Decision = "deny"
)

type Action struct {
	Tool      string
	Command   string
	Path      string
	ReadOnly  bool
	Dangerous bool
	Detail    string
}

type Rule struct {
	Tool     string
	Pattern  string
	Decision Decision
}

type Engine struct {
	Mode           modes.Mode
	Rules          []Rule
	Workspace      string
	ExtraDirs      []string
	AllowPush      bool
	NonInteractive bool
}

func (e *Engine) Check(a Action) Decision {
	for _, r := range e.Rules {
		if r.Decision != Deny {
			continue
		}
		if matchRule(r, a) {
			return Deny
		}
	}
	if secrets.IsProtectedPath(a.Path) {
		return Deny
	}
	if a.Path != "" && !e.withinWorkspace(a.Path) && !a.ReadOnly {
		return Deny
	}
	if e.Mode.ReadOnly() {
		if a.ReadOnly {
			return e.applyRules(a, Allow)
		}
		return Deny
	}
	for _, r := range e.Rules {
		if matchRule(r, a) {
			return r.Decision
		}
	}
	if a.Dangerous {
		if e.Mode.AutoApprove() {
			return e.applyRules(a, Ask)
		}
		return Ask
	}
	if e.Mode.AutoApprove() {
		return Allow
	}
	return Ask
}

func (e *Engine) applyRules(a Action, def Decision) Decision {
	for _, r := range e.Rules {
		if matchRule(r, a) {
			return r.Decision
		}
	}
	return def
}

func (d Decision) Allows() bool { return d == Allow }

func (e *Engine) Resolve(d Decision) Decision {
	if d == Ask && e.NonInteractive {
		return Deny
	}
	if d == Ask && e.Mode.AutoApprove() {
		return Allow
	}
	return d
}

func matchRule(r Rule, a Action) bool {
	if r.Tool != "" && r.Tool != "*" && !strings.EqualFold(r.Tool, a.Tool) {
		return false
	}
	if r.Pattern == "" || r.Pattern == "*" {
		return true
	}
	target := a.Command
	if target == "" {
		target = a.Path
	}
	if target == "" {
		target = a.Detail
	}
	return globMatch(r.Pattern, target)
}

func globMatch(pattern, s string) bool {
	pattern = strings.TrimSpace(pattern)
	if pattern == s {
		return true
	}
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(s, strings.TrimSuffix(pattern, "*"))
	}
	if strings.HasPrefix(pattern, "*") {
		return strings.HasSuffix(s, strings.TrimPrefix(pattern, "*"))
	}
	if strings.Contains(pattern, "*") {
		re := "^" + regexp.QuoteMeta(pattern) + "$"
		re = strings.ReplaceAll(re, `\*`, ".*")
		matched, _ := regexp.MatchString(re, s)
		return matched
	}
	return strings.Contains(s, pattern)
}

func (e *Engine) withinWorkspace(p string) bool {
	p = strings.TrimSpace(p)
	if p == "" || p == "." {
		return true
	}
	if !filepath.IsAbs(p) {
		return true
	}
	roots := append([]string{e.Workspace}, e.ExtraDirs...)
	for _, root := range roots {
		if root == "" {
			continue
		}
		root = filepath.Clean(root)
		if p == root || strings.HasPrefix(p, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

var dangerousPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\brm\s+-[a-zA-Z]*r[a-zA-Z]*f\b`),
	regexp.MustCompile(`\brm\s+-[a-zA-Z]*f[a-zA-Z]*r\b`),
	regexp.MustCompile(`\bmkfs\b`),
	regexp.MustCompile(`\bdd\b.*\bof=/dev/`),
	regexp.MustCompile(`>\s*/dev/sd`),
	regexp.MustCompile(`\bshutdown\b|\breboot\b|\bhalt\b`),
	regexp.MustCompile(`\bgit\s+push\b.*(--force|-f)\b`),
	regexp.MustCompile(`\bgit\s+reset\s+--hard\b`),
	regexp.MustCompile(`\bgit\s+clean\s+-[a-zA-Z]*f`),
	regexp.MustCompile(`\b(curl|wget)\b.*\|\s*(sh|bash|zsh)\b`),
	regexp.MustCompile(`\bchmod\s+-R\s+777\b`),
	regexp.MustCompile(`\bsudo\b`),
	regexp.MustCompile(`\bnpm\s+publish\b`),
	regexp.MustCompile(`\bgit\s+push\b.*\b(main|master)\b`),
	regexp.MustCompile(`:\s*\(\)\s*\{\s*:\|:&\s*\}`),
	regexp.MustCompile(`\b(DROP|TRUNCATE)\s+(TABLE|DATABASE)\b`),
}

var forbiddenPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\brm\s+-[a-zA-Z]*r[a-zA-Z]*f\s+/(\s|$|\*)`),
	regexp.MustCompile(`\brm\s+-[a-zA-Z]*f[a-zA-Z]*r\s+/(\s|$|\*)`),
	regexp.MustCompile(`\brm\s+-rf\s+/\*`),
	regexp.MustCompile(`\bmkfs\b`),
	regexp.MustCompile(`\bdd\b.*\bof=/dev/`),
	regexp.MustCompile(`>\s*/dev/sd`),
	regexp.MustCompile(`\bgit\s+push\b.*(--force|-f)\b`),
	regexp.MustCompile(`\bgit\s+push\b.*--force-with-lease\b`),
	regexp.MustCompile(`\b(curl|wget)\b.*\|\s*(sh|bash|zsh)\b`),
	regexp.MustCompile(`\bsudo\b`),
	regexp.MustCompile(`\bnpm\s+publish\b`),
	regexp.MustCompile(`\bshutdown\b|\breboot\b|\bhalt\b`),
	regexp.MustCompile(`:\s*\(\)\s*\{\s*:\|:&\s*\}`),
}

func IsForbiddenCommand(cmd string) bool {
	low := strings.ToLower(cmd)
	for _, re := range forbiddenPatterns {
		if re.MatchString(low) {
			return true
		}
	}
	if secrets.ContainsSecret(cmd) {
		return true
	}
	return false
}

func IsDangerousCommand(cmd string) bool {
	low := strings.ToLower(cmd)
	for _, re := range dangerousPatterns {
		if re.MatchString(low) {
			return true
		}
	}
	if secrets.ContainsSecret(cmd) {
		return true
	}
	return false
}

func ParseRules(lines []string) []Rule {
	var rules []Rule
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var dec Decision
		switch {
		case strings.HasPrefix(line, "deny:"):
			dec = Deny
			line = strings.TrimPrefix(line, "deny:")
		case strings.HasPrefix(line, "ask:"):
			dec = Ask
			line = strings.TrimPrefix(line, "ask:")
		case strings.HasPrefix(line, "allow:"):
			dec = Allow
			line = strings.TrimPrefix(line, "allow:")
		default:
			dec = Allow
		}
		tool := "*"
		pattern := line
		if i := strings.IndexByte(line, '('); i >= 0 && strings.HasSuffix(line, ")") {
			tool = strings.TrimSpace(line[:i])
			pattern = strings.TrimSuffix(line[i+1:], ")")
		}
		rules = append(rules, Rule{Tool: tool, Pattern: strings.TrimSpace(pattern), Decision: dec})
	}
	return rules
}
