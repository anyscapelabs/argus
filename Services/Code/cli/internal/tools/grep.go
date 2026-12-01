package tools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"argus-code/internal/secrets"
)

type Grep struct{}

func (Grep) Name() string { return "grep" }
func (Grep) Description() string {
	return "Search file contents for a pattern (regex). Returns matching lines with file:line."
}
func (Grep) ReadOnly() bool  { return true }
func (Grep) Dangerous() bool { return false }
func (Grep) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"pattern":{"type":"string"},"path":{"type":"string"},"glob":{"type":"string","description":"Filter files, e.g. *.go"},"case_insensitive":{"type":"boolean"}},"required":["pattern"]}`)
}

func (Grep) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	var args struct {
		Pattern         string `json:"pattern"`
		Path            string `json:"path"`
		Glob            string `json:"glob"`
		CaseInsensitive bool   `json:"case_insensitive"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	root := tc.Workspace
	if args.Path != "" {
		root = args.Path
		if !filepath.IsAbs(root) {
			root = filepath.Join(tc.Workspace, root)
		}
	}
	if rg, err := exec.LookPath("rg"); err == nil {
		rgArgs := []string{"--line-number", "--no-heading", "--color=never", "-S"}
		if args.CaseInsensitive {
			rgArgs = append(rgArgs, "-i")
		}
		if args.Glob != "" {
			rgArgs = append(rgArgs, "-g", args.Glob)
		}
		rgArgs = append(rgArgs, args.Pattern, root)
		out, _ := exec.CommandContext(ctx, rg, rgArgs...).Output()
		res := strings.TrimRight(string(out), "\n")
		if len(res) > 20000 {
			res = res[:20000]
		}
		return Result{Content: secrets.Redact(res)}, nil
	}
	var b strings.Builder
	count := 0
	_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			if info.Name() == ".git" || info.Name() == "node_modules" || info.Name() == ".argus" {
				return filepath.SkipDir
			}
			return nil
		}
		if args.Glob != "" {
			if ok, _ := filepath.Match(args.Glob, info.Name()); !ok {
				return nil
			}
		}
		data, err := os.ReadFile(p)
		if err != nil || len(data) > maxReadBytes {
			return nil
		}
		if strings.IndexByte(string(data), 0) >= 0 {
			return nil
		}
		lines := strings.Split(string(data), "\n")
		rel, _ := filepath.Rel(root, p)
		for i, line := range lines {
			if matchPattern(args.Pattern, line, args.CaseInsensitive) {
				b.WriteString(rel + ":" + itoa(i+1) + ":" + secrets.Redact(line) + "\n")
				count++
				if count > 500 {
					return filepath.SkipDir
				}
			}
		}
		return nil
	})
	return Result{Content: b.String()}, nil
}

func matchPattern(pattern, s string, ci bool) bool {
	if ci {
		return strings.Contains(strings.ToLower(s), strings.ToLower(pattern))
	}
	return strings.Contains(s, pattern)
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}
