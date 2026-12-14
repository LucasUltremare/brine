// Live state: a snapshot from the REST API kept current by the event feed
// (/api/v1/events). Reconnects with backoff, resumes from the last seq, and
// refetches the snapshot when the daemon says "resync".
import { useEffect, useSyncExternalStore } from "react";
import { api, wsURL } from "./api";
import { backoff } from "./backoff";
import { applyEvent, type FeedEvent, type Folder, type Project, type SessionMap } from "./sessions";

export interface FeedState {
  sessions: SessionMap;
  projects: Project[];
  folders: Folder[];
  connected: boolean;
  loaded: boolean;
}

const STATS_EVERY_MS = 5000;

const byName = <T extends { name: string }>(a: T, b: T) => a.name.localeCompare(b.name);

class Feed {
  private state: FeedState = { sessions: new Map(), projects: [], folders: [], connected: false, loaded: false };
  private readonly listeners = new Set<() => void>();
  private readonly handlers = new Map<string, Set<(data: unknown) => void>>();
  private ws: WebSocket | null = null;
  private seq = 0;
  private attempt = 0;
  private retry: ReturnType<typeof setTimeout> | undefined;
  private statsTimer: ReturnType<typeof setInterval> | undefined;
  private buffer: FeedEvent[] | null = null;
  private started = false;

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    this.start();
    return () => this.listeners.delete(listener);
  };

  getSnapshot = (): FeedState => this.state;

  /** Listen for one event type (e.g. "network.changed"). */
  on(type: string, fn: (data: unknown) => void): () => void {
    let set = this.handlers.get(type);
    if (!set) this.handlers.set(type, (set = new Set()));
    set.add(fn);
    return () => set.delete(fn);
  }

  private set(patch: Partial<FeedState>): void {
    this.state = { ...this.state, ...patch };
    for (const l of this.listeners) l();
  }

  private start(): void {
    if (this.started) return;
    this.started = true;
    this.connect();
    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState !== "visible") return;
      if (!this.ws || this.ws.readyState > WebSocket.OPEN) {
        clearTimeout(this.retry);
        this.attempt = 0;
        this.connect();
      }
      void this.refreshStats();
    });
    this.statsTimer = setInterval(() => {
      if (document.visibilityState === "visible" && this.state.connected) void this.refreshStats();
    }, STATS_EVERY_MS);
  }

  private connect(): void {
    const ws = new WebSocket(wsURL(`/api/v1/events?since=${this.seq}`));
    this.ws = ws;
    ws.onmessage = (msg) => {
      const e = JSON.parse(String(msg.data)) as FeedEvent;
      if (e.type === "hello" || e.type === "resync") {
        this.attempt = 0;
        this.set({ connected: true });
        const resuming = e.type === "hello" && this.seq > 0 && e.seq === this.seq && this.state.loaded;
        this.seq = e.seq;
        if (!resuming) void this.snapshot();
        return;
      }
      this.seq = e.seq;
      if (this.buffer) {
        this.buffer.push(e);
        return;
      }
      this.apply(e);
    };
    ws.onclose = () => {
      if (this.ws !== ws) return;
      this.set({ connected: false });
      // A refused upgrade looks like any close: ask whether we are still signed in
      // (a 401 there shows the sign-in screen).
      if (this.attempt === 1) void api.check().catch(() => {});
      this.retry = setTimeout(() => this.connect(), backoff(this.attempt++));
    };
  }

  private apply(e: FeedEvent): void {
    for (const fn of this.handlers.get(e.type) ?? []) fn(e.data);
    switch (e.type) {
      case "project.added":
      case "project.updated": {
        const p = e.data as Project;
        this.set({ projects: [...this.state.projects.filter((x) => x.id !== p.id), p].sort(byName) });
        return;
      }
      case "project.removed": {
        const { id } = e.data as { id: string };
        this.set({ projects: this.state.projects.filter((x) => x.id !== id) });
        return;
      }
      case "folders.changed":
        this.set({ folders: (e.data as Folder[] | null) ?? [] });
        return;
    }
    const next = applyEvent(this.state.sessions, e);
    if (next !== this.state.sessions) this.set({ sessions: next });
  }

  /** Snapshot, then replay whatever arrived meanwhile (events carry full state). */
  private async snapshot(): Promise<void> {
    this.buffer = [];
    try {
      const [sessions, projects, folders] = await Promise.all([api.sessions(true), api.projects(), api.folders()]);
      this.set({
        sessions: new Map(sessions.map((s) => [s.id, s])),
        projects: projects.sort(byName),
        folders,
        loaded: true,
      });
    } catch {
      /* the next reconnect retries */
    } finally {
      const pending = this.buffer ?? [];
      this.buffer = null;
      for (const e of pending) this.apply(e);
    }
  }

  async refreshStats(): Promise<void> {
    try {
      const list = await api.sessions(true);
      const next = new Map(this.state.sessions);
      for (const s of list) {
        const prev = next.get(s.id);
        if (prev) next.set(s.id, { ...prev, stats: s.stats ?? null, container_state: s.container_state });
      }
      this.set({ sessions: next });
    } catch {
      /* ignore */
    }
  }

  /** Sign-out and tests. */
  stop(): void {
    clearTimeout(this.retry);
    clearInterval(this.statsTimer);
    const ws = this.ws;
    this.ws = null;
    ws?.close();
    // Signing in again starts over.
    this.started = false;
    this.seq = 0;
    this.attempt = 0;
    this.set({ sessions: new Map(), projects: [], folders: [], connected: false, loaded: false });
    if (this.listeners.size) queueMicrotask(() => this.listeners.size && this.start());
  }
}

export const feed = new Feed();

export function useFeed(): FeedState {
  return useSyncExternalStore(feed.subscribe, feed.getSnapshot);
}

/** Runs fn for every event of a type while the component is mounted. */
export function useFeedEvent(type: string, fn: (data: unknown) => void): void {
  useEffect(() => feed.on(type, fn), [type, fn]);
}
