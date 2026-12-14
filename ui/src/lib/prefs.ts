// Per-device preferences (Settings → Theme). Other paired devices keep their own.
import { useSyncExternalStore } from "react";
import type { CLI } from "./sessions";

export type Theme = "graphite" | "navy" | "light" | "oled";

/** auto: what the browser or the system prefers. */
export type Language = "auto" | "en" | "pt-BR";

export interface Prefs {
  theme: Theme;
  language: Language;
  termFontSize: number;
  /** A short chime when a session needs you or finishes. */
  sound: boolean;
  /** System notifications while Brine's tab is in the background. */
  notify: boolean;
  /** This browser is subscribed to Web Push (works with the tab closed). */
  push: boolean;
  /** Session ids this device stays quiet about. */
  mutes: string[];
  /** The CLI new tasks use (the last one picked on this device). */
  taskCli: CLI;
}

const KEY = "brine.prefs";
// The desktop app shows native notifications from the start; browsers ask first.
const desktop = typeof navigator !== "undefined" && navigator.userAgent.includes("BrineDesktop/");
const DEFAULTS: Prefs = {
  theme: "graphite",
  language: "auto",
  termFontSize: 13,
  sound: false,
  notify: desktop,
  push: false,
  mutes: [],
  taskCli: "claude",
};
const listeners = new Set<() => void>();

export const THEME_IDS: readonly Theme[] = ["graphite", "navy", "light", "oled"];

/** The CLIs a task can run (a plain shell cannot do a task). */
export const TASK_CLIS: readonly CLI[] = ["claude", "codex", "gemini", "antigravity"];

/** The browser chrome colour (meta theme-color) for a theme. */
export function themeColor(t: Theme): string {
  return { graphite: "#0f0f10", navy: "#050d1b", light: "#f4f4f5", oled: "#000000" }[t];
}

/** Saved preferences from storage, with defaults for anything missing or unknown. */
export function parsePrefs(raw: string | null): Prefs {
  if (!raw) return DEFAULTS;
  const p = { ...DEFAULTS, ...(JSON.parse(raw) as Partial<Prefs>) };
  if (!THEME_IDS.includes(p.theme)) p.theme = DEFAULTS.theme;
  if (!["auto", "en", "pt-BR"].includes(p.language)) p.language = DEFAULTS.language;
  if (!TASK_CLIS.includes(p.taskCli)) p.taskCli = DEFAULTS.taskCli;
  return p;
}

function load(): Prefs {
  try {
    return parsePrefs(localStorage.getItem(KEY));
  } catch {
    /* private mode or bad JSON */
  }
  return DEFAULTS;
}

let current = typeof localStorage === "undefined" ? DEFAULTS : load();

export function applyTheme(p: Prefs = current): void {
  document.documentElement.dataset.theme = p.theme;
  document.querySelector('meta[name="theme-color"]')?.setAttribute("content", themeColor(p.theme));
}

export function setPrefs(patch: Partial<Prefs>): void {
  current = { ...current, ...patch };
  try {
    localStorage.setItem(KEY, JSON.stringify(current));
  } catch {
    /* ignore */
  }
  applyTheme(current);
  listeners.forEach((l) => l());
}

export function savedLanguage(): Language {
  return current.language;
}

/** Changes the language and loads the page again: many texts are constants. */
export function setLanguage(l: Language): void {
  if (l === current.language) return;
  setPrefs({ language: l });
  location.reload();
}

export function usePrefs(): Prefs {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => current,
  );
}
