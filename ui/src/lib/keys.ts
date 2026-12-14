// Extra keys for phones.

/** Ctrl + key: a letter becomes its control code (Ctrl+C = \x03). */
export function withCtrl(ch: string): string {
  if (ch.length !== 1) return ch;
  const c = ch.toUpperCase().charCodeAt(0);
  if (c >= 64 && c <= 95) return String.fromCharCode(c - 64); // @ A-Z [ \ ] ^ _
  if (ch === " ") return "\x00";
  if (ch === "?") return "\x7f";
  return ch;
}

export interface ExtraKey {
  id: string;
  label: string;
  /** Bytes to send; absent for the Ctrl modifier. */
  send?: string;
  aria?: string;
}

export const EXTRA_KEYS: readonly ExtraKey[] = Object.freeze([
  { id: "esc", label: "Esc", send: "\x1b", aria: "Escape" },
  { id: "tab", label: "Tab", send: "\t", aria: "Tab" },
  { id: "ctrl", label: "Ctrl", aria: "Control (applies to the next key)" },
  { id: "up", label: "↑", send: "\x1b[A", aria: "Arrow up" },
  { id: "down", label: "↓", send: "\x1b[B", aria: "Arrow down" },
  { id: "left", label: "←", send: "\x1b[D", aria: "Arrow left" },
  { id: "right", label: "→", send: "\x1b[C", aria: "Arrow right" },
  { id: "enter", label: "⏎", send: "\r", aria: "Enter" },
  { id: "pipe", label: "|", send: "|" },
  { id: "tilde", label: "~", send: "~" },
  { id: "slash", label: "/", send: "/" },
  { id: "dash", label: "-", send: "-" },
]);
