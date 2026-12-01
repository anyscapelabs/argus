import type { CommandInfo, ModelInfo, PermissionRequestData, SessionInfo, StateData, SubagentInfo } from "./protocol.js";

export type Block =
  | { id: string; kind: "user"; text: string }
  | { id: string; kind: "assistant"; text: string; streaming: boolean }
  | { id: string; kind: "thinking"; text: string }
  | { id: string; kind: "tool"; toolID: string; name: string; input: string; output: string; isError?: boolean; status: "running" | "done" | "error" }
  | { id: string; kind: "notice"; text: string; tone: "info" | "warn" | "error" };

export interface AppState {
  hello?: { product: string; version: string; workspace: string };
  state: StateData;
  blocks: Block[];
  busyTurnID?: string;
  permission?: PermissionRequestData;
  commands: CommandInfo[];
  models: ModelInfo[];
  sessions: SessionInfo[];
  subagents: SubagentInfo[];
  modelPickerOpen: boolean;
  sessionPickerOpen: boolean;
  modelSel: number;
  sessionSel: number;
  subView: number;
}

export const initialState: AppState = {
  state: { model: "", mode: "build", workspace: "", tokens_in: 0, tokens_out: 0, context_window: 0 },
  blocks: [],
  commands: [],
  models: [],
  sessions: [],
  subagents: [],
  modelPickerOpen: false,
  sessionPickerOpen: false,
  modelSel: 0,
  sessionSel: 0,
  subView: 0,
};

export function reduce(state: AppState, ev: any): AppState {
  const d = ev.data;
  switch (ev.type) {
    case "hello":
      return { ...state, hello: d, state: { ...state.state, model: d.model, mode: d.mode, workspace: d.workspace, session_id: d.session_id } };
    case "state":
      return { ...state, state: d };
    case "commands":
      return { ...state, commands: d.items ?? [] };
    case "models":
      return { ...state, models: d.items ?? [] };
    case "sessions":
      return { ...state, sessions: d.items ?? [] };
    case "session.history": {
      const blocks: Block[] = [];
      const msgs = d.messages ?? [];
      for (let i = 0; i < msgs.length; i++) {
        const m = msgs[i];
        if (m.role === "user" && m.text) {
          blocks.push({ id: `hist-u-${i}`, kind: "user", text: m.text });
        } else if (m.role === "assistant") {
          if (m.text) blocks.push({ id: `hist-a-${i}`, kind: "assistant", text: m.text, streaming: false });
          for (let j = 0; j < (m.tool_calls ?? []).length; j++) {
            const tc = m.tool_calls![j];
            blocks.push({ id: `hist-tc-${i}-${j}-${tc.id}`, kind: "tool", toolID: tc.id || `hist-tc-${i}-${j}`, name: tc.name, input: tc.input, output: "", status: "running" });
          }
        } else if (m.role === "tool") {
          for (let j = 0; j < (m.tool_results ?? []).length; j++) {
            const tr = m.tool_results![j];
            const idx = blocks.findIndex((b) => b.kind === "tool" && b.toolID === tr.tool_use_id);
            if (idx >= 0) {
              const b = blocks[idx] as any;
              blocks[idx] = { ...b, output: tr.content, isError: !!tr.is_error, status: tr.is_error ? "error" : "done" };
            } else {
              blocks.push({ id: `hist-tr-${i}-${j}`, kind: "tool", toolID: tr.tool_use_id || `hist-tr-${i}-${j}`, name: "tool", input: "", output: tr.content, isError: !!tr.is_error, status: tr.is_error ? "error" : "done" });
            }
          }
        }
      }
      return { ...state, blocks, busyTurnID: undefined, permission: undefined };
    }
    case "subagents":
      return { ...state, subagents: d.items ?? [] };
    case "ui.models.open":
      return { ...state, modelPickerOpen: true, sessionPickerOpen: false, modelSel: 0 };
    case "ui.models.close":
      return { ...state, modelPickerOpen: false };
    case "ui.models.sel":
      return { ...state, modelSel: d.sel };
    case "ui.sessions.open":
      return { ...state, sessionPickerOpen: true, modelPickerOpen: false, sessionSel: 0 };
    case "ui.sessions.close":
      return { ...state, sessionPickerOpen: false };
    case "ui.sessions.sel":
      return { ...state, sessionSel: d.sel };
    case "ui.subview":
      return { ...state, subView: d.num ?? 0 };
    case "user.message":
      return { ...state, busyTurnID: d.turn_id, blocks: [...state.blocks, { id: d.turn_id + ":user", kind: "user", text: d.text }] };
    case "assistant.delta":
    case "assistant.thinking": {
      const isThinking = ev.type === "assistant.thinking";
      const kind = isThinking ? "thinking" : "assistant";
      const id = d.turn_id + ":" + kind;
      const blocks = state.blocks.slice();
      let merged = false;
      // Merge all contiguous delta events of same block at tail (supports batched flush).
      for (let i = blocks.length - 1; i >= 0; i--) {
        const b = blocks[i];
        if (b.id === id && b.kind === kind) {
          if (kind === "assistant") blocks[i] = { ...(b as any), text: (b as any).text + d.text, streaming: true };
          else blocks[i] = { ...(b as any), text: (b as any).text + d.text };
          merged = true;
          break;
        }
        if (b.kind === "assistant" || b.kind === "thinking") break;
      }
      if (!merged) {
        if (kind === "assistant") blocks.push({ id, kind: "assistant", text: d.text, streaming: true });
        else blocks.push({ id, kind: "thinking", text: d.text });
      }
      return { ...state, blocks };
    }
    case "tool.start":
      return { ...state, blocks: [...state.blocks, { id: d.tool_id, kind: "tool", toolID: d.tool_id, name: d.name, input: d.input, output: "", status: "running" }] };
    case "tool.result": {
      const blocks = state.blocks.map((b) => b.kind === "tool" && b.toolID === d.tool_id ? { ...b, output: d.content, isError: !!d.is_error, status: d.is_error ? "error" : "done" } as Block : b);
      return { ...state, blocks };
    }
    case "notice":
      return { ...state, blocks: [...state.blocks, { id: `notice-${Date.now()}-${Math.random()}`, kind: "notice", text: d.text, tone: d.kind === "error" ? "error" : d.kind === "warn" ? "warn" : "info" }] };
    case "permission.request":
      return { ...state, permission: d };
    case "permission.clear":
      return { ...state, permission: undefined };
    case "turn.done": {
      const id = d.turn_id + ":assistant";
      const hadAssistant = state.blocks.some((b) => b.kind === "assistant" && b.id === id);
      const blocks = state.blocks.map((b) => b.kind === "assistant" && b.id === id ? { ...b, streaming: false } : b);
      if (d.output && d.output !== "__quit__" && !hadAssistant) {
        blocks.push({ id, kind: "assistant", text: d.output, streaming: false });
      }
      if (d.error) blocks.push({ id: `err-${d.turn_id}`, kind: "notice", text: d.error, tone: "error" });
      if (d.stopped) blocks.push({ id: `stop-${d.turn_id}`, kind: "notice", text: "Cancelled.", tone: "warn" });
      return { ...state, blocks, busyTurnID: undefined, permission: undefined };
    }
    case "error":
      return { ...state, blocks: [...state.blocks, { id: `err-${Date.now()}`, kind: "notice", text: ev.error || "Unknown error", tone: "error" }] };
    default:
      return state;
  }
}
