export const PROTOCOL_VERSION = 1;

export type Decision = "allow" | "ask" | "deny";

export interface Envelope<T = unknown> {
  v: number;
  type: string;
  id?: string;
  req_id?: string;
  ok?: boolean;
  error?: string;
  data?: T;
}

export interface HelloData {
  protocol_version: number;
  product: string;
  version: string;
  workspace: string;
  model: string;
  mode: string;
  session_id?: string;
}

export interface StateData {
  model: string;
  mode: string;
  workspace: string;
  session_id?: string;
  session_name?: string;
  tokens_in: number;
  tokens_out: number;
  context_window: number;
  updates_available?: boolean;
  update_latest?: string;
}

export interface CommandInfo {
  name: string;
  description: string;
  usage?: string;
  aliases?: string[];
}

export interface SessionInfo {
  ID: string;
  CWD: string;
  Name: string;
  Model: string;
  Mode: string;
  Created: string;
  Updated: string;
  Path: string;
  Summary: string;
  Count: number;
}

export interface ModelInfo {
  id: string;
  provider: string;
  display_name?: string;
}

export interface SubagentInfo {
  num: number;
  task: string;
  status: string;
  output?: string;
  events?: string[];
  error?: string;
}

export interface AssistantDeltaData { turn_id: string; text: string; }
export interface ThinkingData { turn_id: string; text: string; }
export interface ToolStartData { turn_id: string; tool_id: string; name: string; input: string; }
export interface ToolResultData { turn_id: string; tool_id: string; name: string; content: string; is_error?: boolean; }
export interface NoticeData { turn_id?: string; text: string; kind?: string; }
export interface PermissionRequestData { request_id: string; turn_id?: string; action: { Tool: string; Command?: string; Path?: string; ReadOnly?: boolean; Dangerous?: boolean; Detail?: string }; }
export interface TurnDoneData { turn_id: string; output: string; error?: string; stopped?: boolean; tokens_in: number; tokens_out: number; }
export interface UserMessageData { turn_id: string; text: string; }
export interface HistoryToolCall { id: string; name: string; input: string; }
export interface HistoryToolResult { tool_use_id: string; content: string; is_error?: boolean; }
export interface HistoryMessage { role: string; text?: string; tool_calls?: HistoryToolCall[]; tool_results?: HistoryToolResult[]; }
export interface SessionHistoryData { session_id: string; messages: HistoryMessage[]; }

export type ServerEvent =
  | ({ type: "hello" } & Envelope<HelloData>)
  | ({ type: "state" } & Envelope<StateData>)
  | ({ type: "assistant.delta" } & Envelope<AssistantDeltaData>)
  | ({ type: "assistant.thinking" } & Envelope<ThinkingData>)
  | ({ type: "tool.start" } & Envelope<ToolStartData>)
  | ({ type: "tool.result" } & Envelope<ToolResultData>)
  | ({ type: "notice" } & Envelope<NoticeData>)
  | ({ type: "permission.request" } & Envelope<PermissionRequestData>)
  | ({ type: "turn.done" } & Envelope<TurnDoneData>)
  | ({ type: "user.message" } & Envelope<UserMessageData>)
  | ({ type: "commands" } & Envelope<{ items: CommandInfo[] }>)
  | ({ type: "models" } & Envelope<{ items: ModelInfo[] }>)
  | ({ type: "sessions" } & Envelope<{ items: SessionInfo[] }>)
  | ({ type: "subagents" } & Envelope<{ items: SubagentInfo[] }>)
  | ({ type: "session.history" } & Envelope<SessionHistoryData>)
  | ({ type: "error" } & Envelope<unknown>);
