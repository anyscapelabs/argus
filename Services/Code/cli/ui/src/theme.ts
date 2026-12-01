export const theme = {
  color: {
    bg: "black",
    surface: "#111318",
    border: "#3b434d",
    borderActive: "#8ab4f8",
    text: "#e6edf3",
    muted: "#c9d1d9",
    dim: "#a6b1bf",
    accent: "#8ab4f8",
    accentSoft: "#22304a",
    success: "#7ee787",
    warn: "#f2cc60",
    error: "#ff7b72",
    user: "#d2a8ff",
    tool: "#79c0ff",
    diffAdd: "#3fb950",
    diffDel: "#f85149",
  },
  glyph: {
    prompt: "›",
    bullet: "•",
    spinner: ["⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"],
  },
};

export type Theme = typeof theme;
