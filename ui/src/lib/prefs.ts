// Per-device preferences (Settings → Theme). Other paired devices keep their own.
import { useSyncExternalStore } from "react";

export type Theme = "graphite" | "navy";

export interface Prefs {
  theme: Theme;
  termFontSize: number;
  /** A short chime when a session needs you or finishes. */
  sound: boolean;
  /** System notifications while Brine's tab is in the background. */
  notify: boolean;
  /** This browser is subscribed to Web Push (works with the tab closed). */
  push: boolean;
  /** Session ids this device stays quiet about. */
  mutes: string[];
}

const KEY = "brine.prefs";
// The desktop app shows native notifications from the start; browsers ask first.
const desktop = typeof navigator !== "undefined" && navigator.userAgent.includes("BrineDesktop/");
const DEFAULTS: Prefs = { theme: "graphite", termFontSize: 13, sound: false, notify: desktop, push: false, mutes: [] };
const listeners = new Set<() => void>();

function load(): Prefs {
  try {
    const raw = localStorage.getItem(KEY);
    if (raw) return { ...DEFAULTS, ...(JSON.parse(raw) as Partial<Prefs>) };
  } catch {
    /* private mode or bad JSON */
  }
  return DEFAULTS;
}

let current = typeof localStorage === "undefined" ? DEFAULTS : load();

export function applyTheme(p: Prefs = current): void {
  document.documentElement.dataset.theme = p.theme;
  document
    .querySelector('meta[name="theme-color"]')
    ?.setAttribute("content", p.theme === "navy" ? "#050d1b" : "#0f0f10");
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

export function usePrefs(): Prefs {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => current,
  );
}
