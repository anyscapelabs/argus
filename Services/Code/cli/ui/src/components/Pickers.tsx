import React from "react";
import { Box, Text } from "ink";
import { theme } from "../theme.js";
import type { ModelInfo, SessionInfo, SubagentInfo } from "../protocol.js";

export function ModelPicker({ items, sel }: { items: ModelInfo[]; sel: number }) {
  const max = 12;
  let start = 0;
  if (items.length > max) {
    start = Math.min(Math.max(0, sel - Math.floor(max / 2)), items.length - max);
  }
  const visible = items.slice(start, start + max);
  return (
    <Box borderStyle="round" borderColor={theme.color.borderActive} paddingX={1} flexDirection="column">
      <Text color={theme.color.accent} bold>Select model <Text color={theme.color.dim}>({items.length ? sel + 1 : 0}/{items.length})</Text></Text>
      <Text color={theme.color.dim}>up/down or j/k · enter select · esc cancel</Text>
      {start > 0 ? <Text color={theme.color.dim}>  ↑ {start} more</Text> : null}
      {visible.map((it, i) => {
        const idx = start + i;
        const selected = idx === sel;
        return (
          <Text key={`${it.provider}-${it.id}-${idx}`} color={selected ? theme.color.accent : theme.color.text} bold={selected}>
            {selected ? "› " : "  "}{it.id}{it.provider ? <Text color={theme.color.dim}> ({it.provider})</Text> : null}
          </Text>
        );
      })}
      {start + max < items.length ? <Text color={theme.color.dim}>  ↓ {items.length - (start + max)} more</Text> : null}
      {items.length === 0 ? <Text color={theme.color.muted}>No models available.</Text> : null}
    </Box>
  );
}

export function SessionPicker({ items, sel }: { items: SessionInfo[]; sel: number }) {
  const max = 12;
  let start = 0;
  if (items.length > max) {
    start = Math.min(Math.max(0, sel - Math.floor(max / 2)), items.length - max);
  }
  const visible = items.slice(start, start + max);
  return (
    <Box borderStyle="round" borderColor={theme.color.borderActive} paddingX={1} flexDirection="column">
      <Text color={theme.color.accent} bold>Select session <Text color={theme.color.dim}>({items.length ? sel + 1 : 0}/{items.length})</Text></Text>
      <Text color={theme.color.dim}>up/down or j/k · enter resume · esc cancel</Text>
      {start > 0 ? <Text color={theme.color.dim}>  ↑ {start} more</Text> : null}
      {visible.map((it, i) => {
        const idx = start + i;
        const selected = idx === sel;
        const label = it.Name || it.Summary || it.ID;
        return (
          <Text key={`${it.ID}-${idx}`} color={selected ? theme.color.accent : theme.color.text} bold={selected}>
            {selected ? "› " : "  "}{it.ID.slice(0, 18)} <Text color={theme.color.dim}>{label.slice(0, 50)}</Text>
          </Text>
        );
      })}
      {start + max < items.length ? <Text color={theme.color.dim}>  ↓ {items.length - (start + max)} more</Text> : null}
      {items.length === 0 ? <Text color={theme.color.muted}>No sessions found.</Text> : null}
    </Box>
  );
}

export function SubagentView({ item, onBack }: { item: SubagentInfo; onBack?: () => void }) {
  return (
    <Box flexDirection="column" paddingX={1} paddingY={0}>
      <Box borderStyle="round" borderColor={theme.color.tool} paddingX={1} flexDirection="column">
        <Text><Text color={theme.color.tool} bold>Subagent {item.num}</Text> <Text color={theme.color.dim}>{item.status}</Text></Text>
        <Text color={theme.color.muted}>Task: {item.task}</Text>
        {item.error ? <Text color={theme.color.error}>Error: {item.error}</Text> : null}
        <Text color={theme.color.dim}>esc back to main</Text>
      </Box>
      <Box marginTop={1} flexDirection="column">
        <Text color={theme.color.accent} bold>Events</Text>
        {(item.events ?? []).slice(-30).map((e, i) => <Text key={i} color={theme.color.muted}>{e}</Text>)}
      </Box>
      <Box marginTop={1} flexDirection="column">
        <Text color={theme.color.accent} bold>Output</Text>
        <Text>{(item.output || "").slice(0, 6000)}</Text>
      </Box>
    </Box>
  );
}
