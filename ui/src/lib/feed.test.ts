import { afterEach, beforeEach, expect, it, vi } from "vitest";
import type { Session } from "./sessions";

const session = (over: Partial<Session>) =>
  ({ id: "s-1", name: "web", status: "running", container_state: "running", ...over }) as Session;
const measured = { CPUPercent: 7, MemBytes: 1, MemLimit: 2 };

let answerStats: (list: Session[]) => void;
let list: Session[];
const sessions = vi.fn((stats?: boolean) =>
  stats ? new Promise<Session[]>((r) => (answerStats = r)) : Promise.resolve(list),
);
vi.mock("./api", () => ({
  api: {
    sessions: (s?: boolean) => sessions(s),
    projects: () => Promise.resolve([]),
    folders: () => Promise.resolve([]),
    check: () => Promise.resolve(),
  },
  wsURL: (p: string) => p,
}));

class FakeSocket {
  static last: FakeSocket;
  static OPEN = 1;
  readyState = 1;
  onmessage: ((m: { data: string }) => void) | null = null;
  onclose: (() => void) | null = null;
  constructor() {
    FakeSocket.last = this;
  }
  close() {}
  say(e: object) {
    this.onmessage?.({ data: JSON.stringify(e) });
  }
}

beforeEach(() => {
  vi.resetModules();
  list = [session({})];
  vi.stubGlobal("WebSocket", FakeSocket);
  vi.stubGlobal("document", { addEventListener: () => {}, visibilityState: "visible" });
});
afterEach(() => vi.unstubAllGlobals());

const settle = () => new Promise((r) => setTimeout(r, 0));

it("shows the list without waiting for CPU and memory, and keeps them over a new list", async () => {
  const { feed } = await import("./feed");
  const off = feed.subscribe(() => {});
  const stats = () => feed.getSnapshot().sessions.get("s-1")?.stats;
  FakeSocket.last.say({ type: "hello", seq: 1 });
  await settle();
  expect(feed.getSnapshot().loaded).toBe(true);
  expect([...feed.getSnapshot().sessions.keys()]).toEqual(["s-1"]);
  expect(stats()).toBeNull();

  // A session made while they are measured stays; its status is the event's.
  FakeSocket.last.say({ type: "session.updated", seq: 2, data: session({ id: "s-2" }) });
  FakeSocket.last.say({ type: "session.updated", seq: 3, data: session({ status: "paused" }) });
  answerStats([session({ stats: measured })]);
  await settle();
  expect(stats()).toEqual(measured);
  expect(feed.getSnapshot().sessions.get("s-1")?.status).toBe("paused");
  expect(feed.getSnapshot().sessions.has("s-2")).toBe(true);

  // A new list has no measurements: the last ones stay until new ones come.
  FakeSocket.last.say({ type: "resync", seq: 9 });
  await settle();
  expect(feed.getSnapshot().sessions.size).toBe(1);
  expect(stats()).toEqual(measured);
  off();
  feed.stop();
});
