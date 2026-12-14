// Settings → Updates: one shared copy of the daemon's update state, kept
// current by `update.changed` events and refetched whenever the event feed
// reconnects (an update restarts the daemon).
import { useSyncExternalStore } from "react";
import { api, type UpdateState } from "./api";
import { feed } from "./feed";

let state: UpdateState | null = null;
const listeners = new Set<() => void>();
let started = false;
let wasConnected = false;

function set(s: UpdateState): void {
  state = s;
  for (const l of listeners) l();
}

function refresh(): void {
  api
    .update()
    .then(set)
    .catch(() => {});
}

function start(): void {
  if (started) return;
  started = true;
  feed.on("update.changed", (d) => set(d as UpdateState));
  feed.subscribe(() => {
    const c = feed.getSnapshot().connected;
    if (c && !wasConnected) refresh();
    wasConnected = c;
  });
  refresh();
}

export function useUpdate(): UpdateState | null {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      start();
      return () => listeners.delete(l);
    },
    () => state,
  );
}

export const updates = {
  check: () => api.checkUpdate().then(set),
  apply: () => api.applyUpdate().then(set),
};

export const shortCommit = (c?: string) => (c ? c.slice(0, 7) : "");
