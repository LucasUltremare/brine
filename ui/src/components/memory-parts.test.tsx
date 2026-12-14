import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import type { Connected, Memory, MemoryFilter, MemorySettings, MemoryStatus } from "../lib/memory";

vi.stubGlobal("window", { addEventListener: () => {} });
const {
  AddMemorySheet,
  ForgetMemorySheet,
  MemoryDetailView,
  MemoryEmpty,
  MemoryFilters,
  MemoryList,
  MemorySettingsView,
  writeNotice,
} = await import("./memory-parts");

const noop = () => {};
const NOW = Date.parse("2026-12-11T12:00:00Z");
const daysAgo = (d: number) => new Date(NOW - d * 86_400_000).toISOString();

const m = (id: string, extra: Partial<Memory> = {}): Memory => ({
  id,
  project_id: "p-1",
  project_name: "api",
  kind: "fix",
  body: `Body ${id}`,
  author: "agent:codex",
  session_id: "s-1",
  session_name: "auth-fix",
  pinned: false,
  created_at: daysAgo(12),
  updated_at: daysAgo(12),
  last_used_at: daysAgo(12),
  use_count: 0,
  ...extra,
});

const pressed = (html: string) =>
  [...html.matchAll(/<button[^>]*aria-pressed="true"[^>]*>(.*?)<\/button>/g)].map((x) =>
    x[1]!.replace(/<[^>]+>/g, "").trim(),
  );

describe("<MemoryFilters>", () => {
  const projects = [
    { id: "p-1", name: "api", count: 3 },
    { id: "p-2", name: "web", count: 1 },
  ];
  const html = (filter: MemoryFilter, list = projects) =>
    renderToStaticMarkup(<MemoryFilters filter={filter} projects={list} onChange={noop} />);

  it("shows a project chip and a kind chip for each, with All pressed", () => {
    const out = html({ project: "", kind: "", q: "" });
    expect(out).toContain('aria-label="Filter by project"');
    expect(out).toContain("web");
    for (const k of ["Decision", "Fix", "Fact", "Task", "Note"]) expect(out).toContain(`>${k}</button>`);
    expect(pressed(out)).toEqual(["All projects", "All kinds"]);
  });

  it("presses the picked project and kind", () => {
    expect(pressed(html({ project: "p-2", kind: "decision", q: "" }))).toEqual(["web 1", "Decision"]);
  });

  it("leaves out the project chips with a single project", () => {
    expect(html({ project: "", kind: "", q: "" }, projects.slice(0, 1))).not.toContain("Filter by project");
  });
});

describe("<MemoryList>", () => {
  it("shows the kind, the text, the project, who wrote it, and a pin when pinned", () => {
    const html = renderToStaticMarkup(
      <MemoryList list={[m("a"), m("b", { pinned: true, kind: "decision" })]} now={NOW} onOpen={noop} />,
    );
    expect(html).toContain("Body a");
    expect(html).toContain("line-clamp-3");
    expect(html).toContain("api · written by Codex in session auth-fix, 12 days ago");
    expect(html).toContain(">Decision</span>");
    expect(html.match(/aria-label="Pinned"/g)).toHaveLength(1);
  });

  it("says why a search result matched", () => {
    const hit = { ...m("a"), score: 1, why: ["words", "same error"] };
    expect(renderToStaticMarkup(<MemoryList list={[hit]} now={NOW} onOpen={noop} />)).toContain(
      "matched: words, same error",
    );
  });

  it("escapes what a memory holds", () => {
    const html = renderToStaticMarkup(
      <MemoryList list={[m("a", { body: '<img src=x onerror="alert(1)">' })]} now={NOW} onOpen={noop} />,
    );
    expect(html).not.toContain("<img");
    expect(html).toContain("&lt;img");
  });
});

describe("<MemoryEmpty>", () => {
  it("says what memory is", () => {
    const html = renderToStaticMarkup(<MemoryEmpty filtered={false} onAdd={noop} />);
    expect(html).toContain("Memory keeps short notes");
    expect(html).toContain("Add a memory");
    expect(renderToStaticMarkup(<MemoryEmpty filtered={false} />)).not.toContain("Add a memory");
    expect(renderToStaticMarkup(<MemoryEmpty filtered />)).toContain("No memories match.");
  });
});

describe("<MemoryDetailView>", () => {
  const connected: Connected[] = [
    { ...m("c1", { body: "Pinned the driver" }), why: "same error", strength: 1 },
    { ...m("c2", { kind: "decision" }), why: "same file: auth/login.go", strength: 0.5 },
    { ...m("c3"), why: "linked", strength: 0.4, other_project: true },
  ];
  const view = (extra: { gone?: boolean; task?: string; readOnly?: boolean; pinned?: boolean; none?: boolean } = {}) =>
    renderToStaticMarkup(
      <MemoryDetailView
        m={m("a", { body: "The full text\non two lines", pinned: !!extra.pinned })}
        connected={connected}
        source={extra.none ? {} : { session: { name: "auth-fix", gone: !!extra.gone }, task: extra.task }}
        now={NOW}
        readOnly={extra.readOnly}
        onOpen={noop}
        onEdit={noop}
        onPin={noop}
        onForget={noop}
      />,
    );

  it("shows the full text", () => {
    expect(view()).toContain("The full text\non two lines");
  });

  it("links the session it came from", () => {
    const html = view();
    expect(html).toMatch(/<button[^>]*class="link[^"]*"[^>]*>auth-fix<\/button>/);
    expect(html).not.toContain("no longer exists");
  });

  it("shows a session that is gone as a grey name, not a link", () => {
    const html = view({ gone: true });
    expect(html).toMatch(
      /<span[^>]*text-\[var\(--t4\)\][^>]*title="This session no longer exists"[^>]*>auth-fix<\/span>/,
    );
    expect(html).not.toMatch(/<button[^>]*>auth-fix<\/button>/);
  });

  it("shows the task when there is one", () => {
    expect(view({ task: "t-1a2b" })).toMatch(/Task<\/span><button[^>]*>t-1a2b<\/button>/);
    expect(view()).not.toContain(">Task</span>");
    expect(view({ none: true })).toContain("Written here, not in a session.");
  });

  it("lists what is connected, with the reason on each", () => {
    const html = view();
    expect(html).toContain('aria-label="Connected"');
    expect(html).toContain("same error");
    expect(html).toContain("same file: auth/login.go");
    expect(html).toContain("linked · other project");
    expect(html).toContain("Pinned the driver");
  });

  it("says when nothing is connected", () => {
    const html = renderToStaticMarkup(
      <MemoryDetailView
        m={m("a")}
        connected={[]}
        source={{}}
        now={NOW}
        onOpen={noop}
        onEdit={noop}
        onPin={noop}
        onForget={noop}
      />,
    );
    expect(html).toContain("Nothing connected yet.");
  });

  it("offers Edit, Pin or Unpin, and Forget, unless view-only", () => {
    const labels = (html: string) =>
      [...html.matchAll(/<button[^>]*class="btn[^"]*"[^>]*>(.*?)<\/button>/g)].map((x) =>
        x[1]!.replace(/<[^>]+>/g, "").trim(),
      );
    expect(labels(view())).toEqual(["Edit", "Pin", "Forget"]);
    expect(labels(view({ pinned: true }))).toEqual(["Edit", "Unpin", "Forget"]);
    expect(labels(view({ readOnly: true }))).toEqual([]);
  });
});

describe("<ForgetMemorySheet>", () => {
  it("asks once, and says it is deleted, not hidden", () => {
    const html = renderToStaticMarkup(<ForgetMemorySheet onConfirm={noop} onClose={noop} />);
    expect(html).toContain("Forget this memory?");
    expect(html).toContain("This is deleted from the file, not hidden.");
    expect(html).toContain(">Forget</button>");
    expect(html).toContain(">Cancel</button>");
  });
});

describe("<AddMemorySheet>", () => {
  it("asks for the kind, the project and the text, and warns about secrets", () => {
    const html = renderToStaticMarkup(<AddMemorySheet projects={[{ id: "p-1", name: "api" }]} onClose={noop} />);
    expect(html).toContain("Add a memory");
    expect(html).toContain(">Kind</legend>");
    expect(html).toContain('<option value="p-1" selected="">api</option>');
    expect(html).toContain("<textarea");
    expect(html).toContain(
      "Don&#x27;t paste passwords or keys. Brine removes what it can recognize, but not everything.",
    );
  });
});

describe("writeNotice", () => {
  it("tells what happened to a write", () => {
    expect(writeNotice({})).toBe("");
    expect(writeNotice({ redacted: 2 })).toBe("Brine removed 2 things that looked like a secret.");
    expect(writeNotice({ duplicate: true, dropped: 1 })).toBe(
      "The same memory was already there, so it was kept once. 1 old memory went to stay under the limits.",
    );
  });
});

describe("<MemorySettingsView>", () => {
  const status: MemoryStatus = {
    total: 42,
    per_project: { "p-1": 42 },
    file_bytes: 3_000_000,
    warn: false,
    limits: { Body: 2000, PerProject: 2000, Total: 20000, WarnBytes: 1, RefuseBytes: 2 },
  };
  const view = (settings: MemorySettings, extra: { readOnly?: boolean; warn?: boolean } = {}) =>
    renderToStaticMarkup(
      <MemorySettingsView
        settings={settings}
        status={settings.enabled ? { ...status, warn: !!extra.warn } : null}
        projects={[{ id: "p-1", name: "api" }]}
        readOnly={extra.readOnly}
        brief={null}
        onEnabled={noop}
        onBrief={noop}
        onPreview={noop}
        onForgetProject={noop}
        onForgetAll={noop}
      />,
    );
  const switches = (html: string) =>
    Object.fromEntries(
      [...html.matchAll(/<button[^>]*role="switch"[^>]*aria-checked="(true|false)"[^>]*aria-label="([^"]+)"/g)].map(
        (x) => [x[2]!, x[1] === "true"],
      ),
    );

  it("off: only the switch and what is never stored", () => {
    const html = view({ enabled: false, brief: true });
    expect(switches(html)).toEqual({ Memory: false });
    expect(html).toContain("Never stored:");
    expect(html).not.toContain("Give new sessions a short brief");
    expect(html).not.toContain("Forget everything");
    expect(html).not.toContain("Preview the brief");
  });

  it("on: the brief switch, the sizes, and forgetting", () => {
    const html = view({ enabled: true, brief: false });
    expect(switches(html)).toEqual({ Memory: true, "Give new sessions a short brief": false });
    expect(html).toContain("42 memories · 3 MB · at most 20,000");
    expect(html).toContain("Preview the brief");
    expect(html).toContain("Forget this project");
    expect(html).toContain(">Forget everything</button>");
    expect(html).toContain("Never stored:");
    expect(html).not.toContain("getting large");
    expect(view({ enabled: true, brief: true }, { warn: true })).toContain("getting large");
  });

  it("view-only: the switches can't be changed and nothing can be forgotten", () => {
    const html = view({ enabled: true, brief: true }, { readOnly: true });
    expect(html.match(/role="switch"[^>]*disabled=""/g)).toHaveLength(2);
    expect(html).not.toContain("Forget");
  });
});
