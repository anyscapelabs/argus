import React from "react";
import { Box, Text } from "ink";
import { theme } from "../theme.js";
import type { StateData } from "../protocol.js";

export function Header({ product, version, state }: { product: string; version: string; state: StateData }) {
  const modeColor = state.mode === "plan" ? theme.color.warn : state.mode === "auto" ? theme.color.error : theme.color.success;
  const ws = state.workspace ? state.workspace.replace(process.env.HOME || "", "~") : "";
  return (
    <Box borderStyle="round" borderColor={theme.color.border} paddingX={1} flexDirection="column">
      <Box justifyContent="space-between">
        <Text><Text color={theme.color.accent} bold>{product}</Text> <Text color={theme.color.dim}>v{version}</Text></Text>
        <Text color={theme.color.dim}>{ws}</Text>
      </Box>
      <Box gap={2}>
        <Text><Text color={theme.color.dim}>mode </Text><Text color={modeColor} bold>{state.mode}</Text></Text>
        <Text><Text color={theme.color.dim}>model </Text><Text color={theme.color.text}>{state.model || "unset"}</Text></Text>
        <Text><Text color={theme.color.dim}>tokens </Text><Text color={theme.color.text}>{state.tokens_in}↑ {state.tokens_out}↓</Text></Text>
        {state.updates_available ? <Text color={theme.color.warn}>update {state.update_latest}</Text> : null}
      </Box>
    </Box>
  );
}
