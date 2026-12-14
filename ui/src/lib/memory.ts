// Memory: short notes sessions, tasks and the user leave about a project, so a
// later session starts knowing what was decided and fixed. Off by default; when
// it is off the UI shows nothing about it (docs/memory-design.md, "UI").
import { useCallback, useEffect, useState, useSyncExternalStore } from "react";
import { api, type AuditEntry, type Settings } from "./api";
import { feed, useFeed, useFeedEvent } from "./feed";
import { t } from "./i18n";
import { ago, CLI_LABEL, type CLI } from "./sessions";

export type MemoryKind = "decision" | "fix" | "fact" | "task" | "note";

export interface Memory {
  id: string;
  project_id: string;
  project_name: string;
  kind: MemoryKind;
  body: string;
  /** user, orchestrator, task, or agent:<cli>. */
  author: string;
  session_id?: string;
  /** Kept as a label after the session is gone. */
  session_name?: string;
  task_id?: string;
  error_sig?: string;
  files?: string[];
  pinned: boolean;
  created_at: string;
  updated_at: string;
  last_used_at: string;
  use_count: number;
}

/** A search result and why it matched ("words", "same error", ...). */
export interface Hit extends Memory {
  score: number;
  why: string[] | null;
  other_project?: boolean;
}

/** A related memory and the reason ("same error", "same file: a.go", "linked"). */
export interface Connected extends Memory {
  why: string;
  strength: number;
  other_project?: boolean;
}

export interface MemoryDetail {
  memory: Memory;
  connected: Connected[] | null;
}

export interface NewMemory {
  kind: MemoryKind;
  project: string;
  body: string;
  links?: string[];
  pinned?: boolean;
}

export interface MemoryPatch {
  body?: string;
  kind?: MemoryKind;
  pinned?: boolean;
  links?: string[];
}

export interface Written {
  memory: Memory;
  /** The same note was there already; it was kept, not added twice. */
  duplicate?: boolean;
  /** How many secrets were removed from the text. */
  redacted?: number;
  /** How many old memories were dropped to stay under the limits. */
  dropped?: number;
}

export interface MemorySettings {
  enabled: boolean;
  /** Give new sessions a short brief. */
  brief: boolean;
}

export interface MemorySettingsPatch {
  enabled?: boolean;
  brief?: boolean;
  /** By project id or name. */
  project_brief?: Record<string, boolean>;
}

/** The store's limits (Go field names: they are sent untagged). */
export interface MemoryLimits {
  Body: number;
  PerProject: number;
  Total: number;
  WarnBytes: number;
  RefuseBytes: number;
}

export interface MemoryStatus {
  total: number;
  /** Count by project id. */
  per_project: Record<string, number> | null;
  file_bytes: number;
  /** The file is past the size the UI warns about. */
  warn: boolean;
  limits: MemoryLimits;
}

export interface MemoryBrief {
  project: string;
  on: boolean;
  brief: { text: string; ids: string[] | null };
}

/** "memory.changed": never holds text. */
export interface MemoryChange {
  project_id: string;
  change: "written" | "updated" | "forgotten" | "dropped";
  id?: string;
  count?: number;
}

export const KINDS: readonly MemoryKind[] = ["decision", "fix", "fact", "task", "note"];

export const KIND_LABEL: Record<MemoryKind, string> = {
  decision: "Decision",
  fix: "Fix",
  fact: "Fact",
  task: "Task",
  note: "Note",
};

/** The kind chip's look (the session chips' classes). */
export const KIND_CHIP: Record<MemoryKind, string> = {
  decision: "done",
  fix: "working",
  fact: "starting",
  task: "paused",
  note: "paused",
};

/** What the Add sheet says about secrets. */
export const SECRET_NOTE = "Don't paste passwords or keys. Brine removes what it can recognize, but not everything.";

/** What Forget says before it deletes. */
export const FORGET_NOTE = "This is deleted from the file, not hidden.";

/** "1 memory", "3 old memories". */
export function countMemories(n: number, old = false): string {
  if (old) return n === 1 ? `${n} old memory` : `${n} old memories`;
  return n === 1 ? `${n} memory` : `${n} memories`;
}

/** Who wrote a memory, as a sentence part: "Codex", "you", "the Brine agent". */
export function authorName(author: string): string {
  if (author === "user") return t("you");
  if (author === "orchestrator") return "the Brine agent";
  if (author === "task") return "a task";
  if (author.startsWith("agent:")) {
    const cli = author.slice("agent:".length);
    return CLI_LABEL[cli as CLI] ?? (cli ? cli[0]!.toUpperCase() + cli.slice(1) : "an agent");
  }
  return author || t("someone");
}

/** "written by Codex in session auth-fix, 12 days ago". */
export function writtenBy(m: Pick<Memory, "author" | "session_name" | "created_at">, now = Date.now()): string {
  const where = m.session_name ? ` in session ${m.session_name}` : "";
  return `written by ${authorName(m.author)}${where}, ${ago(m.created_at, now)}`;
}

export interface MemoryFilter {
  /** Project id; "" is every project. */
  project: string;
  /** "" is every kind. */
  kind: MemoryKind | "";
  /** Search text; "" lists newest first. */
  q: string;
}

export const NO_FILTER: MemoryFilter = { project: "", kind: "", q: "" };

/** How many memories one page of the list asks for. */
export const PAGE = 50;

/** The query string for GET /api/v1/memory. */
export function memoryQuery(f: MemoryFilter, before?: number): string {
  const p = new URLSearchParams();
  if (f.project) p.set("project", f.project);
  if (f.kind) p.set("kind", f.kind);
  const q = f.q.trim();
  if (q) p.set("q", q);
  p.set("limit", String(PAGE));
  if (before !== undefined && !q) p.set("before", String(before));
  return p.toString();
}

/** Keeps what matches the project and kind chips. */
export function filterMemories<T extends Pick<Memory, "project_id" | "kind">>(
  list: readonly T[],
  f: Pick<MemoryFilter, "project" | "kind">,
): T[] {
  return list.filter((m) => (!f.project || m.project_id === f.project) && (!f.kind || m.kind === f.kind));
}

/** The project chips: projects that have memories, by name, with their count. */
export function projectChips(
  perProject: Record<string, number> | null | undefined,
  projects: readonly { id: string; name: string }[],
): { id: string; name: string; count: number }[] {
  const out: { id: string; name: string; count: number }[] = [];
  for (const p of projects) {
    const count = perProject?.[p.id] ?? 0;
    if (count > 0) out.push({ id: p.id, name: p.name, count });
  }
  return out.sort((a, b) => a.name.localeCompare(b.name));
}

/** Where to ask for the next page: the oldest memory's time, or none at the end. */
export function nextBefore(list: readonly Pick<Memory, "created_at">[], pageSize = PAGE): number | undefined {
  if (list.length < pageSize) return undefined;
  const last = list[list.length - 1];
  return last ? Date.parse(last.created_at) : undefined;
}

export interface Source {
  /** The session it came from; gone when the session no longer exists. */
  session?: { name: string; gone: boolean };
  task?: string;
}

/** Where a memory came from, with the session's current name when it is still there. */
export function sourceOf(
  m: Pick<Memory, "session_id" | "session_name" | "task_id">,
  sessions: ReadonlyMap<string, { name: string }>,
): Source {
  const out: Source = {};
  if (m.session_id || m.session_name) {
    const live = m.session_id ? sessions.get(m.session_id) : undefined;
    const name = live?.name ?? m.session_name ?? "";
    if (name) out.session = { name, gone: !live };
  }
  if (m.task_id) out.task = m.task_id;
  return out;
}

/** The reason on a Connected row: "same file: a.go", "linked · other project". */
export function connectedWhy(c: Pick<Connected, "why" | "other_project">): string {
  return c.other_project ? `${c.why} · other project` : c.why;
}

/** Memory shows anywhere only when it is on (an older daemon has no memory settings at all). */
export function memoryVisible(ms: MemorySettings | null | undefined): boolean {
  return !!ms?.enabled;
}

/** The memory part of GET /settings. */
export function memorySettingsOf(s: Pick<Settings, "memory">): MemorySettings {
  return s.memory ?? { enabled: false, brief: false };
}

// ---------- the switch, shared by the sidebar, the page and Settings ----------

class MemorySwitch {
  private state: MemorySettings | null = null;
  private readonly listeners = new Set<() => void>();
  private started = false;

  subscribe = (l: () => void): (() => void) => {
    this.listeners.add(l);
    if (!this.started) {
      this.started = true;
      // Turned on or off on another device.
      feed.on("audit.added", (d) => {
        const a = (d as AuditEntry).action;
        if (a === "set_memory" || a === "set_memory_brief") void this.load();
      });
      void this.load();
    }
    return () => this.listeners.delete(l);
  };

  getSnapshot = (): MemorySettings | null => this.state;

  set(s: MemorySettings | null): void {
    this.state = s;
    for (const l of this.listeners) l();
  }

  async load(): Promise<void> {
    try {
      const s = await api.settings();
      this.set(memorySettingsOf(s));
    } catch {
      /* keep what we had */
    }
  }
}

export const memorySwitch = new MemorySwitch();

/** The memory settings (null until loaded), reloaded when the feed reconnects. */
export function useMemorySettings(): MemorySettings | null {
  const s = useSyncExternalStore(memorySwitch.subscribe, memorySwitch.getSnapshot);
  const { connected } = useFeed();
  useEffect(() => {
    if (connected) void memorySwitch.load();
  }, [connected]);
  return s;
}

export function useMemoryOn(): boolean {
  return memoryVisible(useMemorySettings());
}

/** Runs fn on every "memory.changed". */
export function useMemoryChanged(fn: (c: MemoryChange) => void): void {
  useFeedEvent(
    "memory.changed",
    useCallback((d: unknown) => fn(d as MemoryChange), [fn]),
  );
}

export interface MemoryList {
  list: (Memory | Hit)[];
  loaded: boolean;
  error: string | null;
  /** Another page can be asked for. */
  more: boolean;
  loadMore: () => void;
}

/** The memories for a filter (a search when f.q is set), refetched on "memory.changed". */
export function useMemories(f: MemoryFilter, on: boolean): MemoryList {
  const [state, setState] = useState<{ key: string; list: (Memory | Hit)[]; error: string | null; more: boolean }>({
    key: "",
    list: [],
    error: null,
    more: false,
  });
  const [tick, setTick] = useState(0);
  const key = JSON.stringify(f);
  const { connected } = useFeed();

  useEffect(() => {
    if (!on) return;
    let live = true;
    const filter = JSON.parse(key) as MemoryFilter;
    const query = memoryQuery(filter);
    const done = (list: (Memory | Hit)[], more: boolean) => live && setState({ key, list, error: null, more });
    const fail = (e: Error) => live && setState({ key, list: [], error: e.message, more: false });
    if (filter.q.trim())
      api.searchMemory(query).then((r) => done(filterMemories(r.results ?? [], filter), false), fail);
    else
      api.memories(query).then((r) => {
        const list = r.memories ?? [];
        done(list, nextBefore(list) !== undefined);
      }, fail);
    return () => {
      live = false;
    };
  }, [key, on, tick, connected]);

  useMemoryChanged(useCallback(() => setTick((t) => t + 1), []));

  const loadMore = useCallback(() => {
    const before = nextBefore(state.list);
    if (before === undefined) return;
    const filter = JSON.parse(key) as MemoryFilter;
    api.memories(memoryQuery(filter, before)).then(
      (r) => {
        const page = r.memories ?? [];
        setState((s) =>
          s.key === key
            ? {
                ...s,
                list: [...s.list, ...page.filter((m) => !s.list.some((x) => x.id === m.id))],
                more: nextBefore(page) !== undefined,
              }
            : s,
        );
      },
      (e: Error) => setState((s) => ({ ...s, error: e.message })),
    );
  }, [key, state.list]);

  const loaded = state.key === key;
  return {
    list: loaded ? state.list : [],
    loaded,
    error: loaded ? state.error : null,
    more: loaded && state.more,
    loadMore,
  };
}

/** One memory and what it is connected to; null while loading, "gone" once forgotten. */
export function useMemoryDetail(id: string | null): {
  detail: MemoryDetail | "gone" | null;
  set: (d: MemoryDetail) => void;
} {
  const [state, setState] = useState<{ id: string; detail: MemoryDetail | "gone" } | null>(null);
  const [tick, setTick] = useState(0);
  useEffect(() => {
    if (!id) return;
    let live = true;
    api.memory(id).then(
      (d) => live && setState({ id, detail: d }),
      () => live && setState({ id, detail: "gone" }),
    );
    return () => {
      live = false;
    };
  }, [id, tick]);
  useMemoryChanged(useCallback(() => setTick((t) => t + 1), []));
  const set = useCallback((d: MemoryDetail) => setState({ id: d.memory.id, detail: d }), []);
  return { detail: state && state.id === id ? state.detail : null, set };
}

/** The sizes in Settings, refetched on "memory.changed". */
export function useMemoryStatus(on: boolean): { status: MemoryStatus | null; reload: () => void } {
  const [status, setStatus] = useState<MemoryStatus | null>(null);
  const reload = useCallback(() => {
    api
      .memoryStatus()
      .then((r) => setStatus(r.status))
      .catch(() => setStatus(null));
  }, []);
  useEffect(() => {
    if (on) reload();
    else setStatus(null);
  }, [on, reload]);
  useMemoryChanged(useCallback(() => on && reload(), [on, reload]));
  return { status, reload };
}
