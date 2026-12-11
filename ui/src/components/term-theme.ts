import type { ITheme } from "@xterm/xterm";

/** xterm colours from the current theme's CSS variables. */
export function terminalTheme(): ITheme {
  const css = getComputedStyle(document.documentElement);
  const bg = css.getPropertyValue("--term-bg").trim() || "#0a0a0b";
  return {
    background: bg,
    foreground: "#d6d6d8",
    cursor: "#ededee",
    cursorAccent: bg,
    selectionBackground: "rgba(255,255,255,0.2)",
    black: "#2e2e31",
    red: "#f87171",
    green: "#4ad4a0",
    yellow: "#f5b83d",
    blue: "#82c5e6",
    magenta: "#a78bfa",
    cyan: "#67e8f9",
    white: "#d6d6d8",
    brightBlack: "#6e6e73",
    brightRed: "#fca5a5",
    brightGreen: "#86efc4",
    brightYellow: "#fcd34d",
    brightBlue: "#a5d8f0",
    brightMagenta: "#c4b5fd",
    brightCyan: "#a5f3fc",
    brightWhite: "#fafafa",
  };
}
