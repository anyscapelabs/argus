package tools

import (
	"context"
	"encoding/json"
	"os"

	"argus-code/internal/permissions"
	"argus-code/internal/secrets"
)

type DeleteFile struct{}

func (DeleteFile) Name() string { return "delete_file" }
func (DeleteFile) Description() string {
	return "Delete a file in the workspace. Permission-gated; protected paths (.env,.git,.ssh,secrets,…) cannot be deleted."
}
func (DeleteFile) ReadOnly() bool  { return false }
func (DeleteFile) Dangerous() bool { return true }
func (DeleteFile) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`)
}

func (DeleteFile) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	var args struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	path, err := resolvePath(tc.Workspace, args.Path)
	if err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	if secrets.IsProtectedPath(path) {
		return Result{Content: "protected path; cannot delete", IsError: true}, nil
	}
	if !allowed(tc, permissions.Action{Tool: "delete_file", Path: path, Dangerous: true}) {
		return Result{Content: "permission denied", IsError: true}, nil
	}
	if err := os.Remove(path); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	return Result{Content: "deleted " + path}, nil
}
