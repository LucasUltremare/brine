// The Ask Brine panel: opens on the right of any screen and keeps its place
// (open, conversation, tab) while you move around and across reloads.
import { useSyncExternalStore } from "react";

export interface DockState {
  open: boolean;
  thread: string | null;
  tab: "chat" | "shell";
}

const KEY = "brine.dock";
let state: DockState = { open: false, thread: null, tab: "chat" };
try {
  const saved = JSON.parse(sessionStorage.getItem(KEY) ?? "null") as Partial<DockState> | null;
  if (saved) state = { ...state, ...saved };
} catch {
  /* no storage */
}
const listeners = new Set<() => void>();

function set(patch: Partial<DockState>): void {
  state = { ...state, ...patch };
  try {
    sessionStorage.setItem(KEY, JSON.stringify(state));
  } catch {
    /* no storage */
  }
  document.documentElement.classList.toggle("brine-docked", state.open);
  listeners.forEach((l) => l());
}
if (typeof document !== "undefined") document.documentElement.classList.toggle("brine-docked", state.open);

export const dock = {
  open: (patch: Partial<Omit<DockState, "open">> = {}) => set({ ...patch, open: true }),
  close: () => set({ open: false }),
  toggle: () => set({ open: !state.open }),
  set,
};

export function useDock(): DockState {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => state,
  );
}
