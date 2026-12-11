// Who this browser is signed in as (set once by the app after auth/check).
import { useSyncExternalStore } from "react";
import type { Identity } from "./api";

let me: Identity | null = null;
const listeners = new Set<() => void>();

export function setMe(i: Identity | null): void {
  me = i;
  listeners.forEach((l) => l());
}

export function useMe(): Identity | null {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => me,
  );
}

/** A view-only device watches but never types or changes anything. */
export function useReadOnly(): boolean {
  return useMe()?.read_only === true;
}
