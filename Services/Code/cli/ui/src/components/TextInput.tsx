import React, { useEffect, useState } from "react";
import { Text, useInput } from "ink";
import { theme } from "../theme.js";

export function TextInput(props: {
  value: string;
  onChange: (v: string) => void;
  onSubmit?: (v: string) => void;
  placeholder?: string;
  focus?: boolean;
}) {
  const { value, onChange, onSubmit, placeholder = "", focus = true } = props;
  const [cursor, setCursor] = useState(value.length);

  useEffect(() => {
    setCursor((c) => Math.max(0, Math.min(value.length, c)));
  }, [value]);

  useInput((input, key) => {
    if (!focus) return;
    if (
      key.upArrow || key.downArrow || key.leftArrow || key.rightArrow ||
      key.pageUp || key.pageDown || key.tab || (key.shift && key.tab) ||
      key.escape || (key.ctrl && input === "c")
    ) {
      if (key.leftArrow) { setCursor((c) => Math.max(0, c - 1)); return; }
      if (key.rightArrow) { setCursor((c) => Math.min(value.length, c + 1)); return; }
      return;
    }
    if (key.return) { onSubmit?.(value); return; }
    if (key.backspace || key.delete) {
      if (cursor > 0) {
        const next = value.slice(0, cursor - 1) + value.slice(cursor);
        onChange(next);
        setCursor(cursor - 1);
      }
      return;
    }
    if (key.ctrl || key.meta) return;
    if (input) {
      const next = value.slice(0, cursor) + input + value.slice(cursor);
      onChange(next);
      setCursor(cursor + input.length);
    }
  }, { isActive: focus });

  if (value.length === 0) {
    const ph = placeholder || " ";
    if (!focus) return <Text color={theme.color.dim}>{ph}</Text>;
    return <Text><Text inverse>{ph[0] || " "}</Text><Text color={theme.color.dim}>{ph.slice(1)}</Text></Text>;
  }

  if (!focus) return <Text color={theme.color.text}>{value}</Text>;

  const before = value.slice(0, cursor);
  const at = value[cursor] ?? " ";
  const after = value.slice(cursor + (value[cursor] ? 1 : 0));
  return <Text color={theme.color.text}>{before}<Text inverse>{at}</Text>{after}</Text>;
}
