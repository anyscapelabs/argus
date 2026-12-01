package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"argus-code/internal/permissions"
	"argus-code/internal/secrets"
)

type Glob struct{}

func (Glob) Name() string { return "glob" }
func (Glob) Description() string {
	return "Find files matching a glob pattern (e.g. **/*.go, src/*.ts). Returns matching paths."
}
func (Glob) ReadOnly() bool  { return true }
func (Glob) Dangerous() bool { return false }
func (Glob) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"pattern":{"type":"string"},"path":{"type":"string","description":"Root directory, default workspace"}},"required":["pattern"]}`)
}

func (Glob) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	var args struct {
		Pattern string `json:"pattern"`
		Path    string `json:"path"`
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
	var matches []string
	pattern := args.Pattern
	if !strings.Contains(pattern, "/") {
		pattern = "**/" + pattern
	}
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			name := info.Name()
			if name == ".git" || name == "node_modules" || name == ".argus" || name == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if matchGlob(pattern, filepath.ToSlash(rel)) || matchGlob(args.Pattern, filepath.ToSlash(rel)) {
			matches = append(matches, rel)
		}
		return nil
	})
	if err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	sort.Strings(matches)
	if len(matches) > 1000 {
		matches = matches[:1000]
	}
	return Result{Content: strings.Join(matches, "\n")}, nil
}

func matchGlob(pattern, name string) bool {
	if pattern == name {
		return true
	}
	var b strings.Builder
	b.WriteString("^")
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		switch c {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				b.WriteString(".*")
				i++
				if i+1 < len(pattern) && pattern[i+1] == '/' {
					i++
				}
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '.', '+', '(', ')', '[', ']', '{', '}', '^', '$', '|', '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteString("$")
	re, err := regexp.Compile(b.String())
	if err != nil {
		return false
	}
	return re.MatchString(name)
}

type ListDir struct{}

func (ListDir) Name() string { return "list_dir" }
func (ListDir) Description() string {
	return "List entries in a directory."
}
func (ListDir) ReadOnly() bool  { return true }
func (ListDir) Dangerous() bool { return false }
func (ListDir) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":[]}`)
}

func (ListDir) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	var args struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(input, &args)
	path, err := resolvePath(tc.Workspace, args.Path)
	if err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	if !allowed(tc, permissions.Action{Tool: "list_dir", Path: path, ReadOnly: true}) {
		return Result{Content: "permission denied", IsError: true}, nil
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	var names []string
	for _, e := range entries {
		name := e.Name()
		if name == ".git" {
			continue
		}
		if e.IsDir() {
			name += "/"
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return Result{Content: strings.Join(names, "\n")}, nil
}

func isSecretName(name string) bool { return secrets.IsProtectedPath(name) }
