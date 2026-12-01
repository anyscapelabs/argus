import React, { useEffect, useReducer, useRef, useState } from "react";
import { Box, Text, useApp, useInput, useStdout } from "ink";
import Spinner from "ink-spinner";
import { BridgeClient } from "./bridge.js";
import { Header } from "./components/Header.js";
import { Transcript } from "./components/Transcript.js";
import { Composer } from "./components/Composer.js";
import { ModelPicker, SessionPicker, SubagentView } from "./components/Pickers.js";
import { initialState, reduce } from "./store.js";
import { theme } from "./theme.js";

export function App({ bridge }: { bridge: BridgeClient }) {
  const { exit } = useApp();
  const { stdout } = useStdout();
  const [state, dispatch] = useReducer(reduce, initialState);
  const [size, setSize] = useState({ rows: stdout.rows || 24, columns: stdout.columns || 80 });
  const [scrollOffset, setScrollOffset] = useState(0);
  const scrollRef = useRef(0);
  useEffect(() => { scrollRef.current = scrollOffset; }, [scrollOffset]);
  const [paletteOpen, setPaletteOpen] = useState(false);

  useEffect(() => {
    const onResize = () => setSize({ rows: stdout.rows || 24, columns: stdout.columns || 80 });
    stdout.on("resize", onResize);
    return () => { stdout.off("resize", onResize); };
  }, [stdout]);

  useEffect(() => {
    const pending: any[] = [];
    let timer: ReturnType<typeof setTimeout> | undefined;
    const flush = () => {
      timer = undefined;
      if (pending.length === 0) return;
      const batch = pending.splice(0, pending.length);
      for (const ev of batch) dispatch(ev);
    };
    const off = bridge.on((ev) => {
      if (ev.type === "assistant.delta" || ev.type === "assistant.thinking") {
        pending.push(ev);
        if (!timer) timer = setTimeout(flush, 50);
        return;
      }
      if (pending.length > 0) { if (timer) { clearTimeout(timer); timer = undefined; } flush(); }
      dispatch(ev);
      if (ev.type === "user.message" || ev.type === "turn.done") setScrollOffset(0);
    });
    return () => { if (timer) clearTimeout(timer); off(); };
  }, [bridge]);
  useEffect(() => {
    bridge.send("hello");
    bridge.send("commands.list");
    bridge.send("state.get");
  }, [bridge]);

  useInput((input, key) => {
    if (key.ctrl && input === "c") { bridge.close(); exit(); return; }

    if (state.subView > 0) {
      if (key.escape) dispatch({ type: "ui.subview", data: { num: 0 } });
      return;
    }

    if (state.permission) return;

    if (!state.modelPickerOpen && !state.sessionPickerOpen) {
      if (key.pageUp || (key.ctrl && input === "u")) { setScrollOffset((s) => Math.min(s + 8, Math.max(0, state.blocks.length - 1))); return; }
      if (key.pageDown || (key.ctrl && input === "d")) { setScrollOffset((s) => Math.max(0, s - 8)); return; }
      if (scrollOffset > 0 && key.escape) { setScrollOffset(0); return; }
    }

    if (state.modelPickerOpen) {
      if (key.escape) { dispatch({ type: "ui.models.close" }); return; }
      if (key.upArrow || input === "k") { dispatch({ type: "ui.models.sel", data: { sel: Math.max(0, state.modelSel - 1) } }); return; }
      if (key.downArrow || input === "j") { dispatch({ type: "ui.models.sel", data: { sel: Math.min(Math.max(0, state.models.length - 1), state.modelSel + 1) } }); return; }
      if (key.return) {
        const item = state.models[state.modelSel];
        if (item) bridge.send("model.set", { model: item.id });
        dispatch({ type: "ui.models.close" });
        return;
      }
      return;
    }

    if (state.sessionPickerOpen) {
      if (key.escape) { dispatch({ type: "ui.sessions.close" }); return; }
      if (key.upArrow || input === "k") { dispatch({ type: "ui.sessions.sel", data: { sel: Math.max(0, state.sessionSel - 1) } }); return; }
      if (key.downArrow || input === "j") { dispatch({ type: "ui.sessions.sel", data: { sel: Math.min(Math.max(0, state.sessions.length - 1), state.sessionSel + 1) } }); return; }
      if (key.return) {
        const item = state.sessions[state.sessionSel];
        if (item) {
          setScrollOffset(0);
          bridge.send("session.resume", { id: item.ID });
        }
        dispatch({ type: "ui.sessions.close" });
        return;
      }
      return;
    }

    if (key.shift && key.tab) {
      const next = state.state.mode === "plan" ? "build" : state.state.mode === "build" ? "auto" : "plan";
      bridge.send("mode.set", { mode: next });
      return;
    }

    if (key.ctrl && /^[1-9]$/.test(input)) {
      const n = Number(input);
      if (state.subagents.some((s) => s.num === n)) dispatch({ type: "ui.subview", data: { num: n } });
      return;
    }
    if (key.ctrl && input === "0") {
      if (state.subagents.some((s) => s.num === 10)) dispatch({ type: "ui.subview", data: { num: 10 } });
      return;
    }
  });

  const busy = !!state.busyTurnID;
  const product = state.hello?.product ?? "Argus";
  const version = state.hello?.version ?? "";

  if (state.subView > 0) {
    const sa = state.subagents.find((s) => s.num === state.subView);
    return (
      <Box flexDirection="column" width={size.columns} height={size.rows}>
        <Header product={product} version={version} state={state.state} />
        <Box flexDirection="column" flexGrow={1} minHeight={0} overflow="hidden">
          {sa ? <SubagentView item={sa} /> : <Box paddingX={1}><Text color={theme.color.error}>Subagent {state.subView} not found. esc to return.</Text></Box>}
        </Box>
      </Box>
    );
  }

  return (
    <Box flexDirection="column" width={size.columns} height={size.rows}>
      <Header product={product} version={version} state={state.state} />
      <Box flexDirection="column" flexGrow={1} minHeight={0}>
        <Transcript blocks={state.blocks} scrollOffset={scrollOffset} />
      </Box>
      <Box flexDirection="column" flexShrink={0} position="relative">
        {busy ? <Box paddingX={1}><Text color={theme.color.warn}><Spinner type="dots" /> working…</Text></Box> : null}
        {state.modelPickerOpen ? (
          <Box position="absolute" marginTop={-18} width="100%">
            <ModelPicker items={state.models} sel={state.modelSel} />
          </Box>
        ) : null}
        {state.sessionPickerOpen ? (
          <Box position="absolute" marginTop={-18} width="100%">
            <SessionPicker items={state.sessions} sel={state.sessionSel} />
          </Box>
        ) : null}
        <Composer
          busy={busy}
          permission={state.permission}
          commands={state.commands}
          active={!state.modelPickerOpen && !state.sessionPickerOpen && state.subView === 0}
          onPaletteChange={setPaletteOpen}
          onScroll={(dir) => {
            setScrollOffset((s) => dir === "up" ? Math.min(s + 1, Math.max(0, state.blocks.length - 1)) : Math.max(0, s - 1));
          }}
          onSubmit={(text) => {
            if (text === "/quit" || text === "/exit") { bridge.close(); exit(); return; }
            if (text === "/models") { bridge.send("models.list"); dispatch({ type: "ui.models.open" }); return; }
            if (text === "/sessions" || text === "/history") { bridge.send("sessions.list"); dispatch({ type: "ui.sessions.open" }); return; }
            setScrollOffset(0);
            bridge.send("submit", { text });
          }}
          onCancel={() => { if (scrollOffset > 0) { setScrollOffset(0); return; } if (busy) bridge.send("cancel"); }}
          onPermission={(decision) => {
            if (!state.permission) return;
            bridge.send("permission.respond", { request_id: state.permission.request_id, decision });
            dispatch({ type: "permission.clear" });
          }}
          onPickCommand={(name) => {
            if (name === "models") { bridge.send("models.list"); dispatch({ type: "ui.models.open" }); return; }
            if (name === "sessions" || name === "history") { bridge.send("sessions.list"); dispatch({ type: "ui.sessions.open" }); return; }
            bridge.send("submit", { text: "/" + name });
          }}
        />
      </Box>
      {state.subagents.length > 0 ? (
        <Box paddingX={1} gap={1}>
          <Text color={theme.color.muted}>subagents</Text>
          {state.subagents.slice(-3).map((s) => <Text key={s.num} color={s.status === "error" ? theme.color.error : theme.color.tool}>[{s.num}] {s.status} ctrl+{s.num}</Text>)}
        </Box>
      ) : null}
    </Box>
  );
}
