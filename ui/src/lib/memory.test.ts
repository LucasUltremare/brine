import { describe, expect, it } from "vitest";
import {
  authorName,
  connectedWhy,
  countMemories,
  filterMemories,
  memoryQuery,
  memorySettingsOf,
  memoryVisible,
  nextBefore,
  NO_FILTER,
  PAGE,
  projectChips,
  sourceOf,
  writtenBy,
  type Memory,
  type MemoryKind,
} from "./memory";

const NOW = Date.parse("2026-12-11T12:00:00Z");
const daysAgo = (d: number) => new Date(NOW - d * 86_400_000).toISOString();

function mem(id: string, kind: MemoryKind, project = "p-1", extra: Partial<Memory> = {}): Memory {
  return {
    id,
    project_id: project,
    project_name: project === "p-1" ? "api" : "web",
    kind,
    body: `body ${id}`,
    author: "user",
    pinned: false,
    created_at: daysAgo(1),
    updated_at: daysAgo(1),
    last_used_at: daysAgo(1),
    use_count: 0,
    ...extra,
  };
}

describe("authorName", () => {
  it("names who wrote it", () => {
    expect(authorName("user")).toBe("you");
    expect(authorName("orchestrator")).toBe("the Brine agent");
    expect(authorName("task")).toBe("a task");
    expect(authorName("agent:codex")).toBe("Codex");
    expect(authorName("agent:claude")).toBe("Claude Code");
    expect(authorName("agent:gemini")).toBe("Gemini CLI");
    expect(authorName("agent:aider")).toBe("Aider");
  });
});

describe("writtenBy", () => {
  it("says who, where and when", () => {
    expect(writtenBy({ author: "agent:codex", session_name: "auth-fix", created_at: daysAgo(12) }, NOW)).toBe(
      "written by Codex in session auth-fix, 12 days ago",
    );
    expect(writtenBy({ author: "user", created_at: daysAgo(0) }, NOW)).toBe("written by you, just now");
  });
});

describe("countMemories", () => {
  it("counts in English", () => {
    expect(countMemories(1)).toBe("1 memory");
    expect(countMemories(0)).toBe("0 memories");
    expect(countMemories(3, "old ")).toBe("3 old memories");
  });
});

describe("memoryQuery", () => {
  it("lists newest first, a page at a time", () => {
    expect(memoryQuery(NO_FILTER)).toBe(`limit=${PAGE}`);
    expect(memoryQuery({ project: "p-1", kind: "fix", q: "" }, 1000)).toBe(
      `project=p-1&kind=fix&limit=${PAGE}&before=1000`,
    );
  });
  it("searches with q, without paging", () => {
    expect(memoryQuery({ project: "", kind: "", q: "  build error " }, 1000)).toBe(`q=build+error&limit=${PAGE}`);
  });
});

describe("filterMemories", () => {
  const list = [mem("a", "fix"), mem("b", "decision"), mem("c", "fix", "p-2"), mem("d", "note", "")];
  const ids = (f: { project: string; kind: MemoryKind | "" }) => filterMemories(list, f).map((m) => m.id);

  it("keeps everything without a filter", () => {
    expect(ids({ project: "", kind: "" })).toEqual(["a", "b", "c", "d"]);
  });
  it("filters by project, by kind, and by both", () => {
    expect(ids({ project: "p-1", kind: "" })).toEqual(["a", "b"]);
    expect(ids({ project: "", kind: "fix" })).toEqual(["a", "c"]);
    expect(ids({ project: "p-2", kind: "fix" })).toEqual(["c"]);
    expect(ids({ project: "p-2", kind: "decision" })).toEqual([]);
  });
});

describe("projectChips", () => {
  it("lists projects that have memories, by name", () => {
    const projects = [
      { id: "p-1", name: "web" },
      { id: "p-2", name: "api" },
      { id: "p-3", name: "docs" },
    ];
    expect(projectChips({ "p-1": 4, "p-2": 1, "p-3": 0, gone: 7 }, projects)).toEqual([
      { id: "p-2", name: "api", count: 1 },
      { id: "p-1", name: "web", count: 4 },
    ]);
    expect(projectChips(null, projects)).toEqual([]);
  });
});

describe("nextBefore", () => {
  it("pages from the oldest memory until a page comes back short", () => {
    const page = [
      mem("a", "fix", "p-1", { created_at: daysAgo(1) }),
      mem("b", "fix", "p-1", { created_at: daysAgo(2) }),
    ];
    expect(nextBefore(page, 2)).toBe(Date.parse(daysAgo(2)));
    expect(nextBefore(page, 3)).toBeUndefined();
    expect(nextBefore([], 0)).toBeUndefined();
  });
});

describe("sourceOf", () => {
  const sessions = new Map([["s-1", { name: "auth-fix-2" }]]);

  it("links a session that is still there, by its current name", () => {
    expect(sourceOf({ session_id: "s-1", session_name: "auth-fix" }, sessions)).toEqual({
      session: { name: "auth-fix-2", gone: false },
    });
  });
  it("keeps the name of a session that is gone", () => {
    expect(sourceOf({ session_id: "s-9", session_name: "old-one", task_id: "t-1" }, sessions)).toEqual({
      session: { name: "old-one", gone: true },
      task: "t-1",
    });
  });
  it("has nothing for a memory written by hand", () => {
    expect(sourceOf({}, sessions)).toEqual({});
  });
});

describe("connectedWhy", () => {
  it("says why, and when it is from another project", () => {
    expect(connectedWhy({ why: "same file: auth/login.go" })).toBe("same file: auth/login.go");
    expect(connectedWhy({ why: "same error", other_project: true })).toBe("same error · other project");
  });
});

describe("memoryVisible", () => {
  it("is only on when the settings say so", () => {
    expect(memoryVisible(null)).toBe(false);
    expect(memoryVisible(memorySettingsOf({}))).toBe(false);
    expect(memoryVisible(memorySettingsOf({ memory: { enabled: false, brief: true } }))).toBe(false);
    expect(memoryVisible(memorySettingsOf({ memory: { enabled: true, brief: false } }))).toBe(true);
  });
});
