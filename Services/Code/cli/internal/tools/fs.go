package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"argus-code/internal/permissions"
	"argus-code/internal/secrets"
)

const maxReadBytes = 256 * 1024

func resolvePath(workspace, p string) (string, error) {
	if p == "" {
		return workspace, nil
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(workspace, p)
	}
	p = filepath.Clean(p)
	if secrets.IsProtectedPath(p) {
		return "", fmt.Errorf("protected path: %s", p)
	}
	return p, nil
}

type ReadFile struct{}

func (ReadFile) Name() string { return "read_file" }
func (ReadFile) Description() string {
	return "Read a UTF-8 text file from the workspace. Returns content with line numbers."
}
func (ReadFile) ReadOnly() bool  { return true }
func (ReadFile) Dangerous() bool { return false }
func (ReadFile) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","description":"File path (relative to workspace or absolute)"},"offset":{"type":"integer","description":"1-based start line"},"limit":{"type":"integer","description":"Max lines to return"}},"required":["path"]}`)
}

func (ReadFile) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	var args struct {
		Path   string `json:"path"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	path, err := resolvePath(tc.Workspace, args.Path)
	if err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	if !allowed(tc, permissions.Action{Tool: "read_file", Path: path, ReadOnly: true}) {
		return Result{Content: "permission denied", IsError: true}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	if len(data) > maxReadBytes {
		data = data[:maxReadBytes]
	}
	if strings.IndexByte(string(data), 0) >= 0 {
		return Result{Content: "binary file, not rendered", IsError: true}, nil
	}
	lines := strings.Split(string(data), "\n")
	start := args.Offset
	if start < 1 {
		start = 1
	}
	end := len(lines)
	if args.Limit > 0 && start-1+args.Limit < end {
		end = start - 1 + args.Limit
	}
	var b strings.Builder
	for i := start - 1; i < end && i < len(lines); i++ {
		fmt.Fprintf(&b, "%d\t%s\n", i+1, secrets.Redact(lines[i]))
	}
	return Result{Content: b.String()}, nil
}

type WriteFile struct{}

func (WriteFile) Name() string { return "write_file" }
func (WriteFile) Description() string {
	return "Create or overwrite a file in the workspace with the given content."
}
func (WriteFile) ReadOnly() bool  { return false }
func (WriteFile) Dangerous() bool { return false }
func (WriteFile) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"content":{"type":"string"}},"required":["path","content"]}`)
}

func (WriteFile) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	var args struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	path, err := resolvePath(tc.Workspace, args.Path)
	if err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	if !allowed(tc, permissions.Action{Tool: "write_file", Path: path}) {
		return Result{Content: "permission denied", IsError: true}, nil
	}
	if secrets.ContainsSecret(args.Content) {
		return Result{Content: "refusing to write content that looks like a secret", IsError: true}, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	old, hadOld := "", false
	if data, err := os.ReadFile(path); err == nil {
		old = string(data)
		hadOld = true
	}
	if err := os.WriteFile(path, []byte(args.Content), 0o644); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	return Result{Content: "WriteFile " + path + "\n" + unifiedDiff(old, args.Content, hadOld)}, nil
}

type EditFile struct{}

func (EditFile) Name() string { return "edit_file" }
func (EditFile) Description() string {
	return "Replace an exact substring in a file. old_string must match uniquely unless replace_all is true."
}
func (EditFile) ReadOnly() bool  { return false }
func (EditFile) Dangerous() bool { return false }
func (EditFile) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"},"old_string":{"type":"string"},"new_string":{"type":"string"},"replace_all":{"type":"boolean"}},"required":["path","old_string","new_string"]}`)
}

func (EditFile) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	var args struct {
		Path       string `json:"path"`
		OldString  string `json:"old_string"`
		NewString  string `json:"new_string"`
		ReplaceAll bool   `json:"replace_all"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	path, err := resolvePath(tc.Workspace, args.Path)
	if err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	if !allowed(tc, permissions.Action{Tool: "edit_file", Path: path}) {
		return Result{Content: "permission denied", IsError: true}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	original := string(data)
	if !strings.Contains(original, args.OldString) {
		return Result{Content: "old_string not found", IsError: true}, nil
	}
	var updated string
	if args.ReplaceAll {
		updated = strings.ReplaceAll(original, args.OldString, args.NewString)
	} else {
		if strings.Count(original, args.OldString) > 1 {
			return Result{Content: "old_string not unique; provide more context or replace_all", IsError: true}, nil
		}
		updated = strings.Replace(original, args.OldString, args.NewString, 1)
	}
	if secrets.ContainsSecret(args.NewString) {
		return Result{Content: "refusing to write content that looks like a secret", IsError: true}, nil
	}
	if err := os.WriteFile(path, []byte(updated), 0o644); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	return Result{Content: "edited " + path}, nil
}

func unifiedDiff(old, new string, hadOld bool) string {
	var b strings.Builder
	if hadOld {
		for _, l := range strings.Split(old, "\n") {
			b.WriteString("-" + l + "\n")
		}
	}
	for _, l := range strings.Split(new, "\n") {
		b.WriteString("+" + l + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func allowed(tc *Context, a permissions.Action) bool {
	if tc.Ask != nil {
		return tc.Ask(a) == permissions.Allow
	}
	if tc.Permissions != nil {
		return tc.Permissions.Check(a).Allows()
	}
	return true
}
