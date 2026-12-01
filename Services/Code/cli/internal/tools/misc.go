package tools

import (
	"context"
	"encoding/json"
	"strings"
)

type TodoWrite struct{}

func (TodoWrite) Name() string { return "todo_write" }
func (TodoWrite) Description() string {
	return "Update the session task list. Provide items with content and status (pending|in_progress|completed)."
}
func (TodoWrite) ReadOnly() bool  { return true }
func (TodoWrite) Dangerous() bool { return false }
func (TodoWrite) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"items":{"type":"array","items":{"type":"object","properties":{"content":{"type":"string"},"status":{"type":"string"}},"required":["content","status"]}}},"required":["items"]}`)
}

func (TodoWrite) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	var args struct {
		Items []TodoItem `json:"items"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return Result{Content: err.Error(), IsError: true}, nil
	}
	if tc.Todo != nil {
		tc.Todo.Items = args.Items
	}
	var b strings.Builder
	for _, it := range args.Items {
		mark := "[ ]"
		switch it.Status {
		case "in_progress":
			mark = "[~]"
		case "completed":
			mark = "[x]"
		}
		b.WriteString(mark + " " + it.Content + "\n")
	}
	if tc.Notice != nil {
		tc.Notice(strings.TrimRight(b.String(), "\n"))
	}
	return Result{Content: "updated todo list"}, nil
}

type Think struct{}

func (Think) Name() string { return "think" }
func (Think) Description() string {
	return "Reason step by step without acting. Input is your scratchpad; no side effects."
}
func (Think) ReadOnly() bool  { return true }
func (Think) Dangerous() bool { return false }
func (Think) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"thought":{"type":"string"}},"required":["thought"]}`)
}

func (Think) Run(ctx context.Context, input json.RawMessage, tc *Context) (Result, error) {
	return Result{Content: "ok"}, nil
}
