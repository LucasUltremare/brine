"use strict";
const test = require("node:test");
const assert = require("node:assert");
const {
  activityKey,
  activityLine,
  clean,
  dataDir,
  errorText,
  formatBytes,
  isBrineURL,
  isExternalOK,
  menuSpec,
  searchPath,
  since,
  trayModel,
} = require("./lib.cjs");

test("data folder matches the daemon", () => {
  assert.equal(dataDir({ BRINE_DATA_DIR: "/x" }, "darwin", "/h"), "/x");
  assert.equal(dataDir({}, "darwin", "/h"), "/h/Library/Application Support/Brine");
  assert.equal(dataDir({ XDG_DATA_HOME: "/d" }, "linux", "/h"), "/d/brine");
  assert.equal(dataDir({}, "linux", "/h"), "/h/.local/share/brine");
});

test("PATH gains the usual install folders once", () => {
  const p = searchPath({ PATH: "/usr/bin:/usr/local/bin" }, "/h").split(":");
  assert.deepEqual(p.slice(0, 2), ["/usr/bin", "/usr/local/bin"]);
  assert.equal(p.filter((d) => d === "/usr/local/bin").length, 1);
  assert.ok(p.includes("/h/go/bin"));
});

test("navigation is locked to the local Brine", () => {
  const o = "http://127.0.0.1:7433";
  assert.ok(isBrineURL("http://127.0.0.1:7433/s/api", o));
  assert.ok(!isBrineURL("http://127.0.0.1:7434/mcp", o));
  assert.ok(!isBrineURL("https://evil.example/", o));
  assert.ok(!isBrineURL("not a url", o));
  assert.ok(isExternalOK("https://github.com/x"));
  assert.ok(!isExternalOK("file:///etc/passwd"));
  assert.ok(!isExternalOK("javascript:alert(1)"));
});

const NOW = Date.parse("2026-12-10T10:57:00Z");
const sessions = [
  { id: "s1", name: "web", cli: "codex", status: "running", attention: "working" },
  {
    id: "s2",
    name: "api",
    cli: "claude",
    project: "api",
    status: "running",
    attention: "waiting",
    attention_at: "2026-12-10T10:55:00Z",
    activity: { tool: "Bash", detail: "npm run migrate" },
  },
  { id: "s3", name: "old", status: "stopped" },
  { id: "s4", name: "docs", status: "running", attention: "done", branch: "brine/docs" },
  { id: "s5", name: "cli", status: "paused" },
  { id: "s6", name: "scratch", cli: "shell", status: "running" },
];

test("menu bar model groups waiting, live and done sessions", () => {
  const m = trayModel(sessions, { host: "workstation.local", now: NOW });
  assert.equal(m.host, "workstation");
  assert.equal(m.live, 5);
  assert.equal(m.waitingCount, 1);
  assert.deepEqual(m.waiting[0], {
    id: "s2",
    name: "api",
    state: "Waiting for you",
    path: "/s/api",
    sub: "Claude Code · api · 2 min",
    prompt: "Bash: npm run migrate",
    key: activityKey({ tool: "Bash", detail: "npm run migrate" }),
  });
  assert.deepEqual(
    m.working.map((s) => `${s.name} ${s.state}`),
    ["cli Paused", "scratch Live", "web Working"],
  );
  assert.deepEqual(m.done, [{ id: "s4", name: "docs", state: "Done", path: "/s/docs", branch: "brine/docs" }]);
  assert.equal(m.more, 0);
  assert.equal(m.autopilot, null);
  assert.equal(m.storage, null);
});

test("menu bar shows autopilot and storage when the daemon has them", () => {
  const m = trayModel([], {
    agent: { mode: "autopilot", pending: 2 },
    usage: { total: 41.8e9, trash: 5e9, spares: 1.2e9 },
  });
  assert.deepEqual(m.autopilot, { pending: 2 });
  assert.deepEqual(m.storage, { used: "41.8 GB", reclaim: "6.2 GB" });
  assert.equal(trayModel([], { agent: { mode: "assist" } }).autopilot, null);
});

test("a waiting session without a known prompt can only be opened", () => {
  const m = trayModel([{ id: "x", name: "x", status: "running", attention: "waiting" }]);
  assert.equal(m.waiting[0].prompt, "");
  const labels = menuSpec(m).map((i) => i.label);
  assert.ok(labels.includes("x — Waiting for you"));
  assert.ok(!labels.includes("Allow"));
  assert.ok(!labels.includes("Deny"));
});

test("long lists are cut and counted", () => {
  const many = Array.from({ length: 20 }, (_, i) => ({
    id: `${i}`,
    name: `s${String(i).padStart(2, "0")}`,
    status: "running",
  }));
  const m = trayModel(many);
  assert.equal(m.working.length, 12);
  assert.equal(m.more, 8);
  assert.ok(menuSpec(m).some((i) => i.label === "8 more…" && i.action.path === "/live"));
});

test("names from the daemon are cleaned for menu labels", () => {
  assert.equal(clean("a\nb‮c\u0007d"), "a b c d");
  assert.equal(clean("x".repeat(50), 10), "xxxxxxxxx…");
  assert.equal(clean(null), "");
  assert.equal(activityLine({ tool: "Bash", detail: "echo " + "y".repeat(100) }).length, 60);
  assert.equal(activityLine({ tool: "mcp__brine__start" }), "brine start");
  assert.equal(activityLine(null), "");
  // "&" is a mnemonic marker in menu labels on Windows and Linux.
  const m = trayModel([{ id: "a", name: "R&D", status: "running" }]);
  assert.ok(menuSpec(m).some((i) => i.label === "R&&D — Running"));
  // Sessions without a name are skipped, not shown as blanks.
  assert.equal(trayModel([{ status: "running" }, null]).live, 0);
});

test("menu follows the mockup: header, autopilot, prompt, lists, actions, storage", () => {
  const m = trayModel(sessions, {
    host: "workstation",
    agent: { mode: "autopilot", pending: 0 },
    usage: { total: 41.8e9, trash: 6.2e9, spares: 0 },
    now: NOW,
  });
  const spec = menuSpec(m, { openAtLogin: true });
  const labels = spec.filter((i) => i.type !== "separator").map((i) => i.label);
  assert.deepEqual(labels, [
    "Brine · workstation · 5 live",
    "Settings…",
    "Autopilot is running",
    "Stop autopilot",
    "api — Waiting for you",
    "Claude Code · api · 2 min",
    "Bash: npm run migrate",
    "Allow",
    "Deny",
    "Open",
    "Live · 3",
    "cli — Paused",
    "scratch — Live",
    "web — Working",
    "Done · 1",
    "docs — Done",
    "New session…",
    "Open Brine",
    "Pair a phone…",
    "41.8 GB used by Brine",
    "Clean up · 6.2 GB…",
    "Open at login",
    "Quit Brine window (sessions keep running)",
  ]);
  const by = (l) => spec.find((i) => i.label === l);
  assert.equal(by("Bash: npm run migrate").enabled, false);
  assert.deepEqual(by("Allow").action, { do: "answer", allow: true, id: "s2", name: "api", key: m.waiting[0].key });
  assert.equal(by("Deny").action.allow, false);
  assert.deepEqual(by("Stop autopilot").action, { do: "stop-autopilot" });
  assert.deepEqual(
    by("docs — Done").submenu.map((i) => i.action),
    [
      { do: "open", path: "/s/docs" },
      { do: "publish", id: "s4", name: "docs", branch: "brine/docs" },
    ],
  );
  assert.deepEqual(by("Pair a phone…").action, { do: "open", path: "/settings/devices" });
  assert.deepEqual(by("Clean up · 6.2 GB…").action, { do: "open", path: "/settings/storage" });
  assert.equal(by("Open at login").checked, true);
  // Only the session's own prompt is shown: no other terminal text reaches the menu.
  assert.ok(!labels.some((l) => /vitest|Edit src/.test(l)));
});

test("offline and empty menus", () => {
  const off = menuSpec({ offline: true, live: 0, waitingCount: 0 }).map((i) => i.label);
  assert.equal(off[0], "Brine is not running");
  assert.ok(off.includes("Quit Brine window (sessions keep running)"));
  const empty = menuSpec(trayModel([])).map((i) => i.label);
  assert.ok(empty.includes("No live sessions"));
});

test("helpers", () => {
  assert.equal(formatBytes(512), "512 B");
  assert.equal(formatBytes(3.4e6), "3 MB");
  assert.equal(formatBytes("bad"), "0 B");
  assert.equal(since("2026-12-10T10:56:30Z", NOW), "just now");
  assert.equal(since("2026-12-10T08:00:00Z", NOW), "2 h");
  assert.equal(since(undefined, NOW), "");
  assert.equal(activityKey(null), "");
  assert.notEqual(activityKey({ tool: "Bash", detail: "a" }), activityKey({ tool: "Bash", detail: "b" }));
  assert.equal(errorText(new Error("no\nremote")), "no remote");
  assert.equal(errorText(null), "Something went wrong");
});
