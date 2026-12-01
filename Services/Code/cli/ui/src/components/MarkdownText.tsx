import React from "react";
import { Box, Text } from "ink";
import { theme } from "../theme.js";

function renderInline(line: string) {
  const parts: React.ReactNode[] = [];
  let rest = line;
  let key = 0;
  const push = (node: React.ReactNode) => parts.push(<React.Fragment key={key++}>{node}</React.Fragment>);
  while (rest.length > 0) {
    const code = rest.match(/`([^`]+)`/);
    const bold = rest.match(/\*\*([^*]+)\*\*/);
    const matches = [code ? { type: "code", m: code } : null, bold ? { type: "bold", m: bold } : null].filter(Boolean) as { type: string; m: RegExpMatchArray }[];
    if (matches.length === 0) { push(rest); break; }
    matches.sort((a, b) => (a.m.index ?? 0) - (b.m.index ?? 0));
    const hit = matches[0];
    const idx = hit.m.index ?? 0;
    if (idx > 0) push(rest.slice(0, idx));
    if (hit.type === "code") push(<Text backgroundColor={theme.color.accentSoft} color={theme.color.accent}> {hit.m[1]} </Text>);
    if (hit.type === "bold") push(<Text bold>{hit.m[1]}</Text>);
    rest = rest.slice(idx + hit.m[0].length);
  }
  return parts;
}

export const MarkdownText = React.memo(function MarkdownText({ text, streaming = false }: { text: string; streaming?: boolean }) {
  const source = streaming ? text + "▍" : text;
  const lines = source.replace(/\r\n/g, "\n").split("\n");
  const out: React.ReactNode[] = [];
  let inCode = false;
  let codeLang = "";
  let codeLines: string[] = [];
  let key = 0;
  const flushCode = () => {
    const content = codeLines.join("\n");
    out.push(
      <Box key={`code-${key++}`} flexDirection="column" borderStyle="round" borderColor={theme.color.border} paddingX={1} marginY={0}>
        {codeLang ? <Text color={theme.color.dim}>{codeLang}</Text> : null}
        <Text color={theme.color.text}>{content}</Text>
      </Box>
    );
    codeLines = []; codeLang = ""; inCode = false;
  };
  for (const line of lines) {
    const fence = line.match(/^```(.*)$/);
    if (fence) {
      if (inCode) { flushCode(); continue; }
      inCode = true; codeLang = fence[1].trim(); continue;
    }
    if (inCode) { codeLines.push(line); continue; }
    if (/^###\s+/.test(line)) { out.push(<Text key={key++} bold color={theme.color.accent}>{line.replace(/^###\s+/, "")}</Text>); continue; }
    if (/^##\s+/.test(line)) { out.push(<Text key={key++} bold color={theme.color.accent}>{line.replace(/^##\s+/, "")}</Text>); continue; }
    if (/^#\s+/.test(line)) { out.push(<Text key={key++} bold color={theme.color.accent}>{line.replace(/^#\s+/, "")}</Text>); continue; }
    if (/^[-*]\s+/.test(line)) { out.push(<Text key={key++}><Text color={theme.color.accent}>{theme.glyph.bullet} </Text>{renderInline(line.replace(/^[-*]\s+/, ""))}</Text>); continue; }
    if (/^\d+\.\s+/.test(line)) { const m = line.match(/^(\d+\.)\s+(.*)$/); out.push(<Text key={key++}><Text color={theme.color.accent}>{m?.[1]} </Text>{renderInline(m?.[2] ?? "")}</Text>); continue; }
    if (line.trim() === "") { out.push(<Text key={key++}> </Text>); continue; }
    out.push(<Text key={key++}>{renderInline(line)}</Text>);
  }
  if (inCode) flushCode();
  return <Box flexDirection="column">{out}</Box>;
});
