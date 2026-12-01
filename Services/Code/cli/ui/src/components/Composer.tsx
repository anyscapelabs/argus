import React, { useMemo, useState } from "react";
import { Box, Text, useInput } from "ink";
import { TextInput } from "./TextInput.js";
import { theme } from "../theme.js";
import type { CommandInfo, PermissionRequestData } from "../protocol.js";

export function Composer(props: {
  busy: boolean;
  permission?: PermissionRequestData;
  commands: CommandInfo[];
  active?: boolean;
  onSubmit: (text: string) => void;
  onCancel: () => void;
  onPermission: (decision: "allow" | "deny") => void;
  onPickCommand: (name: string) => void;
  onPaletteChange?: (open: boolean) => void;
  onScroll?: (dir: "up" | "down") => void;
}) {
  const [value, setValue] = useState("");
  const active = props.active ?? true;
  const filtered = useMemo(() => {
    if (!value.startsWith("/") || value.includes(" ")) return [];
    const q = value.slice(1).toLowerCase();
    return props.commands.filter((c) => String(c.name).toLowerCase().startsWith(q));
  }, [value, props.commands]);
  const [sel, setSel] = useState(0);
  const max = 8;
  let start = 0;
  if (filtered.length > max) {
    start = Math.min(Math.max(0, sel - Math.floor(max / 2)), filtered.length - max);
  }
  const visible = filtered.slice(start, start + max);
  React.useEffect(() => { props.onPaletteChange?.(filtered.length > 0); }, [filtered.length > 0]);

  useInput((input, key) => {
    if (props.permission) {
      if (input === "y" || input === "Y" || key.return) props.onPermission("allow");
      if (input === "a" || input === "A") props.onPermission("allow");
      if (input === "n" || input === "N" || key.escape) props.onPermission("deny");
      return;
    }
    if (!active) return;
    if (key.escape) { props.onCancel(); return; }
    if (key.shift && key.tab) return;
    if (filtered.length > 0) {
      if (key.upArrow) { setSel((s) => Math.max(0, s - 1)); return; }
      if (key.downArrow) { setSel((s) => Math.min(filtered.length - 1, s + 1)); return; }
      if (key.tab) {
        const cmd = filtered[sel] ?? filtered[0];
        if (cmd) { setValue("/" + cmd.name + " "); setSel(0); }
        return;
      }
      return;
    }
    if (key.upArrow) { props.onScroll?.("up"); return; }
    if (key.downArrow) { props.onScroll?.("down"); return; }
  }, { isActive: active || !!props.permission });

  if (props.permission) {
    const a = props.permission.action;
    const desc = a.Command ? `${a.Tool}: ${a.Command}` : a.Path ? `${a.Tool}: ${a.Path}` : a.Tool;
    return (
      <Box borderStyle="round" borderColor={theme.color.warn} paddingX={1} flexDirection="column">
        <Text color={theme.color.warn} bold>Permission required</Text>
        <Text>{desc}</Text>
        <Text color={theme.color.muted}>y allow · n deny · a always · esc deny</Text>
      </Box>
    );
  }

  const paletteRows = filtered.length > 0
    ? Math.min(filtered.length, max) + (start > 0 ? 1 : 0) + (start + max < filtered.length ? 1 : 0) + 2
    : 0;

  return (
    <Box flexDirection="column" width="100%">
      <Box flexDirection="column">
        <Box borderStyle="round" borderColor={props.busy ? theme.color.warn : theme.color.borderActive} paddingX={1}>
          <Text color={theme.color.accent} bold>{theme.glyph.prompt} </Text>
          <TextInput
            focus={active && !props.permission}
            value={value}
            onChange={(v) => { setValue(v); setSel(0); }}
            onSubmit={(v) => {
              const text = v.trim();
              if (!text) return;
              if (filtered.length > 0 && !text.includes(" ")) {
                const cmd = filtered[sel] ?? filtered[0];
                if (cmd) {
                  if (cmd.name === "models" || cmd.name === "sessions" || cmd.name === "history") {
                    setValue(""); setSel(0); props.onSubmit("/" + cmd.name); return;
                  }
                  if (text.toLowerCase() !== "/" + cmd.name) {
                    setValue("/" + cmd.name + " "); setSel(0); return;
                  }
                }
              }
              setValue(""); setSel(0);
              props.onSubmit(text);
            }}
            placeholder={props.busy ? "Running… esc to cancel" : "Ask anything, /command, !shell, @file"}
          />
        </Box>
        {filtered.length > 0 ? (
          <Box position="absolute" width="100%" marginTop={-paletteRows} flexDirection="column">
            <Box borderStyle="round" borderColor={theme.color.borderActive} paddingX={1} flexDirection="column">
              {start > 0 ? <Text color={theme.color.dim}>  ↑ {start} more</Text> : null}
              {visible.map((c, i) => {
                const idx = start + i;
                const selected = idx === sel;
                return (
                  <Text key={c.name} color={selected ? theme.color.accent : theme.color.muted} bold={selected}>
                    {selected ? "› " : "  "}/{c.name} <Text color={theme.color.dim}>{c.description}</Text>
                  </Text>
                );
              })}
              {start + max < filtered.length ? <Text color={theme.color.dim}>  ↓ {filtered.length - (start + max)} more</Text> : null}
            </Box>
          </Box>
        ) : null}
        <Box paddingX={1} marginTop={0}>
          <Text color={theme.color.muted}>shift+tab mode · / commands · ↑↓ scroll · pgup/pgdn page · esc cancel · ctrl+c quit</Text>
        </Box>
      </Box>
    </Box>
  );
}
