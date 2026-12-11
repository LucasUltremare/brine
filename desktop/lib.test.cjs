"use strict";
const test = require("node:test");
const assert = require("node:assert");
const { dataDir, isBrineURL, isExternalOK, searchPath, trayModel } = require("./lib.cjs");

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

test("menu bar lists sessions that need you first", () => {
  const m = trayModel([
    { name: "web", status: "running", attention: "working" },
    { name: "api", status: "running", attention: "waiting" },
    { name: "old", status: "stopped" },
    { name: "docs", status: "running", attention: "done" },
    { name: "cli", status: "paused" },
  ]);
  assert.equal(m.waiting, 1);
  assert.equal(m.live, 4);
  assert.deepEqual(
    m.items.map((i) => i.label),
    ["● api — needs you", "docs — done", "cli — paused", "web"],
  );
  assert.equal(m.items[0].path, "/s/api");
});
