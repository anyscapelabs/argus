import React from "react";
import { Box, Text } from "ink";
import { theme } from "../theme.js";
import type { Block } from "../store.js";
import { MarkdownText } from "./MarkdownText.js";

function truncate(s: string, max = 1200) {
  if (s.length <= max) return s;
  return s.slice(0, max) + "\n… truncated …";
}

const ToolBlock = React.memo(function ToolBlock({ b }: { b: Extract<Block, { kind: "tool" }> }) {
  const color = b.status === "error" ? theme.color.error : b.status === "running" ? theme.color.warn : theme.color.tool;
  const icon = b.status === "running" ? "◌" : b.status === "error" ? "✕" : "✓";
  return (
    <Box flexDirection="column" borderStyle="round" borderColor={color} paddingX={1} marginBottom={1}>
      <Text><Text color={color} bold>{icon} {b.name}</Text> <Text color={theme.color.muted}>{b.input.slice(0, 140)}</Text></Text>
      {b.output ? <Text color={b.isError ? theme.color.error : theme.color.muted}>{truncate(b.output, 1600)}</Text> : <Text color={theme.color.dim}>running…</Text>}
    </Box>
  );
});

export function Transcript({ blocks, scrollOffset = 0 }: { blocks: Block[]; scrollOffset?: number }) {
  const windowSize = 60;
  const total = blocks.length;
  const maxOffset = Math.max(0, total - 1);
  const clamped = Math.max(0, Math.min(scrollOffset, maxOffset));
  const end = Math.max(0, total - clamped);
  const start = Math.max(0, end - windowSize);
  const visible = blocks.slice(start, end);
  const hiddenAbove = start;
  const hiddenBelow = total - end;

  return (
    <Box flexDirection="column" flexGrow={1} minHeight={0} paddingX={1} paddingY={0} overflow="hidden">
      {hiddenAbove > 0 ? <Text color={theme.color.dim}>↑ {hiddenAbove} earlier messages (pgup/pgdn or ctrl+u/ctrl+d to scroll)</Text> : null}
      <Box flexDirection="column" flexGrow={1} justifyContent="flex-end">
        {visible.map((b) => {
          if (b.kind === "user") return <Box key={b.id} marginBottom={1}><Text color={theme.color.user} bold>{theme.glyph.prompt} </Text><Text color={theme.color.text}>{b.text}</Text></Box>;
          if (b.kind === "assistant") return <Box key={b.id} marginBottom={1} flexDirection="column"><Text color={theme.color.accent} bold>argus</Text><MarkdownText text={b.text} streaming={b.streaming} /></Box>;
          if (b.kind === "thinking") return <Box key={b.id} marginBottom={1}><Text color={theme.color.dim} italic>{truncate(b.text, 300)}</Text></Box>;
          if (b.kind === "tool") return <ToolBlock key={b.id} b={b} />;
          if (b.kind === "notice") {
            const color = b.tone === "error" ? theme.color.error : b.tone === "warn" ? theme.color.warn : theme.color.muted;
            return <Box key={b.id} marginBottom={1}><Text color={color}>{b.text}</Text></Box>;
          }
          return null;
        })}
      </Box>
      {hiddenBelow > 0 ? <Text color={theme.color.dim}>↓ {hiddenBelow} newer messages</Text> : null}
    </Box>
  );
}
