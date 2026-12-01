package uibridge

import (
	"encoding/json"

	"argus-code/internal/permissions"
	"argus-code/internal/provider"
	"argus-code/internal/session"
)

const ProtocolVersion = 1

type Envelope struct {
	V     int             `json:"v"`
	Type  string          `json:"type"`
	ID    string          `json:"id,omitempty"`
	ReqID string          `json:"req_id,omitempty"`
	OK    bool            `json:"ok,omitempty"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

type HelloData struct {
	ProtocolVersion int    `json:"protocol_version"`
	Product         string `json:"product"`
	Version         string `json:"version"`
	Workspace       string `json:"workspace"`
	Model           string `json:"model"`
	Mode            string `json:"mode"`
	SessionID       string `json:"session_id,omitempty"`
}

type StateData struct {
	Model            string `json:"model"`
	Mode             string `json:"mode"`
	Workspace        string `json:"workspace"`
	SessionID        string `json:"session_id,omitempty"`
	SessionName      string `json:"session_name,omitempty"`
	TokensIn         int    `json:"tokens_in"`
	TokensOut        int    `json:"tokens_out"`
	ContextWindow    int    `json:"context_window"`
	UpdatesAvailable bool   `json:"updates_available,omitempty"`
	UpdateLatest     string `json:"update_latest,omitempty"`
}

type AssistantDeltaData struct {
	TurnID string `json:"turn_id"`
	Text   string `json:"text"`
}

type ThinkingData struct {
	TurnID string `json:"turn_id"`
	Text   string `json:"text"`
}

type ToolStartData struct {
	TurnID string `json:"turn_id"`
	ToolID string `json:"tool_id"`
	Name   string `json:"name"`
	Input  string `json:"input"`
}

type ToolResultData struct {
	TurnID  string `json:"turn_id"`
	ToolID  string `json:"tool_id"`
	Name    string `json:"name"`
	Content string `json:"content"`
	IsError bool   `json:"is_error,omitempty"`
}

type NoticeData struct {
	TurnID string `json:"turn_id,omitempty"`
	Text   string `json:"text"`
	Kind   string `json:"kind,omitempty"`
}

type PermissionRequestData struct {
	RequestID string             `json:"request_id"`
	TurnID    string             `json:"turn_id,omitempty"`
	Action    permissions.Action `json:"action"`
}

type PermissionResponseData struct {
	RequestID string               `json:"request_id"`
	Decision  permissions.Decision `json:"decision"`
}

type UserMessageData struct {
	TurnID string `json:"turn_id"`
	Text   string `json:"text"`
}

type TurnDoneData struct {
	TurnID    string `json:"turn_id"`
	Output    string `json:"output"`
	Error     string `json:"error,omitempty"`
	Stopped   bool   `json:"stopped,omitempty"`
	TokensIn  int    `json:"tokens_in"`
	TokensOut int    `json:"tokens_out"`
}

type SubmitData struct {
	Text string `json:"text"`
}

type SetModeData struct {
	Mode string `json:"mode"`
}

type SetModelData struct {
	Model string `json:"model"`
}

type ResumeSessionData struct {
	ID string `json:"id"`
}

type SessionsData struct {
	Items []session.Info `json:"items"`
}

type HistoryToolCall struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Input string `json:"input"`
}

type HistoryToolResult struct {
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
	IsError   bool   `json:"is_error,omitempty"`
}

type HistoryMessage struct {
	Role        string              `json:"role"`
	Text        string              `json:"text,omitempty"`
	ToolCalls   []HistoryToolCall   `json:"tool_calls,omitempty"`
	ToolResults []HistoryToolResult `json:"tool_results,omitempty"`
}

type SessionHistoryData struct {
	SessionID string           `json:"session_id"`
	Messages  []HistoryMessage `json:"messages"`
}

type ModelsData struct {
	Items []provider.ModelInfo `json:"items"`
}

type CommandsData struct {
	Items []CommandInfo `json:"items"`
}

type CommandInfo struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Usage       string   `json:"usage,omitempty"`
	Aliases     []string `json:"aliases,omitempty"`
}

type SubagentsData struct {
	Items []SubagentInfo `json:"items"`
}

type SubagentInfo struct {
	Num    int      `json:"num"`
	Task   string   `json:"task"`
	Status string   `json:"status"`
	Output string   `json:"output,omitempty"`
	Events []string `json:"events,omitempty"`
	Error  string   `json:"error,omitempty"`
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}
