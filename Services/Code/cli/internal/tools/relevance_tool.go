package tools

import (
	"context"
	"encoding/json"
	"strings"

	"argus-code/internal/secrets"
)

type RelevanceTool struct{}

func (RelevanceTool) Name() string { return "relevance" }
func (RelevanceTool) Description() string {
	return "Record a durable user preference for the Relevance feature. category: style|tooling|workflow|testing|naming|verbosity|safety|architecture|other. scope: global|project|session."
}
func (RelevanceTool) ReadOnly() bool  { return false }
func (RelevanceTool) Dangerous() bool { return false }
func (RelevanceTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"},"category":{"type":"string"},"scope":{"type":"string"}},"required":["text"]}`)
}

func (RelevanceTool) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	var args struct {
		Text     string `json:"text"`
		Category string `json:"category"`
		Scope    string `json:"scope"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	if strings.TrimSpace(args.Text) == "" {
		return Result{Content: "empty preference", IsError: true}, nil
	}
	if secrets.ContainsSecret(args.Text) {
		return Result{Content: "refusing to store a secret", IsError: true}, nil
	}
	if tc.Relevance == nil {
		return Result{Content: "relevance store unavailable", IsError: true}, nil
	}
	category := args.Category
	if category == "" {
		category = "other"
	}
	scope := args.Scope
	if scope == "" {
		scope = "project"
	}
	if err := tc.Relevance.AddPreference(args.Text, category, scope, "inferred"); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	return Result{Content: "recorded preference"}, nil
}

type MemoryTool struct{}

func (MemoryTool) Name() string { return "memory" }
func (MemoryTool) Description() string {
	return "Read or append project memory. action: read|note."
}
func (MemoryTool) ReadOnly() bool  { return false }
func (MemoryTool) Dangerous() bool { return false }
func (MemoryTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["read","note"]},"text":{"type":"string"}},"required":["action"]}`)
}

func (MemoryTool) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	var args struct {
		Action string `json:"action"`
		Text   string `json:"text"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	if tc.Memory == nil {
		return Result{Content: "memory store unavailable", IsError: true}, nil
	}
	if args.Action == "note" {
		if secrets.ContainsSecret(args.Text) {
			return Result{Content: "refusing to store a secret", IsError: true}, nil
		}
		if err := tc.Memory.Note(args.Text); err != nil {
			return Result{Content: err.Error(), IsError: true}, nil
		}
		return Result{Content: "noted"}, nil
	}
	return Result{Content: tc.Memory.ReadProject()}, nil
}
