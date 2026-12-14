import { describe, expect, it } from "vitest";
import type { Digest, DigestEntry, Plan } from "./api";
import {
  activityText,
  duration,
  editedSteps,
  parsePaste,
  PLAN_STEPS_MAX,
  progress,
  stepStatus,
  stepsText,
  windowText,
} from "./autopilot";

const plan: Plan = {
  id: "pl-1",
  title: "Billing revamp",
  created_at: "2026-12-10T23:10:00Z",
  steps: [
    { n: 1, text: "Map the routes", state: "done", updated_at: "2026-12-10T23:30:00Z", session: "api-1" },
    { n: 2, text: "Webhook", state: "doing", updated_at: "2026-12-11T05:54:00Z", session: "api-1" },
    { n: 3, text: "Migration", state: "blocked", note: "host database", updated_at: "2026-12-11T02:05:00Z" },
    { n: 4, text: "PDF export", state: "todo", updated_at: "2026-12-10T23:10:00Z" },
  ],
};

const entry = (e: Partial<DigestEntry>): DigestEntry => ({
  id: 1,
  at: "2026-12-11T07:38:00Z",
  actor: "agent:ask-brine",
  action: "send_input",
  target: "api-1",
  detail: "",
  outcome: "auto, ok",
  ...e,
});

describe("parsePaste", () => {
  it("turns lines into steps and drops bullets, numbers and blank lines", () => {
    const p = parsePaste("# Billing revamp\n\n1. Map the routes\r\n- [ ] Webhook\n  * Migration  \n2) PDF export\n\n");
    expect(p).toEqual({ title: "Billing revamp", steps: ["Map the routes", "Webhook", "Migration", "PDF export"] });
  });
  it("has no title without a heading, and caps the steps", () => {
    const p = parsePaste(Array.from({ length: 60 }, (_, i) => `step ${i}`).join("\n"));
    expect(p.title).toBe("");
    expect(p.steps).toHaveLength(PLAN_STEPS_MAX);
  });
  it("keeps a heading after the first step out of the steps", () => {
    expect(parsePaste("one\n## Later\ntwo")).toEqual({ title: "", steps: ["one", "two"] });
  });
});

describe("editedSteps", () => {
  it("keeps the steps whose text is unchanged, in their new order", () => {
    const lines = [...stepsText(plan).split("\n").reverse(), "New one"];
    expect(editedSteps(plan, lines)).toEqual([
      { text: "PDF export", session: undefined, was: 4 },
      { text: "Migration", session: undefined, was: 3 },
      { text: "Webhook", session: "api-1", was: 2 },
      { text: "Map the routes", session: "api-1", was: 1 },
      { text: "New one" },
    ]);
  });
  it("starts fresh without a plan", () => {
    expect(editedSteps(null, ["a"])).toEqual([{ text: "a" }]);
  });
});

describe("plan words", () => {
  const now = Date.parse("2026-12-11T07:42:00Z");
  it("counts done steps", () => {
    expect(progress(plan)).toEqual({ done: 1, total: 4 });
    expect(progress(null)).toEqual({ done: 0, total: 0 });
  });
  it("says what each state means", () => {
    expect(plan.steps.map((s) => stepStatus(s, now))).toEqual([
      "done",
      "in progress · 1 h 48 m",
      "Needs you: host database",
      "not started",
    ]);
  });
  it("formats durations", () => {
    expect(duration(30_000)).toBe("under a minute");
    expect(duration(12 * 60_000)).toBe("12 m");
    expect(duration((8 * 60 + 32) * 60_000)).toBe("8 h 32 m");
    expect(duration(2 * 3600_000)).toBe("2 h");
    expect(duration(72 * 3600_000)).toBe("3 days");
  });
});

describe("digest", () => {
  const d: Digest = {
    mode: "autopilot",
    running: true,
    since: "2026-12-10T23:10:00Z",
    until: "2026-12-11T07:42:00Z",
    counts: { answered: 14, finished: 3, published: 1, needs_you: 1 },
    activity: [],
    total: 31,
  };
  it("names the window", () => {
    expect(windowText(d, Date.parse("2026-12-11T07:42:00Z"))).toEqual({
      title: "While you were away",
      span: "running 8 h 32 m",
    });
    expect(windowText({ ...d, running: false, last_run: { since: d.since, until: "2026-12-11T07:42:00Z" } })).toEqual({
      title: "Last 24 hours",
      span: "Autopilot ran 8 h 32 m",
    });
  });
  it("words each kind of activity", () => {
    expect(activityText(entry({ kind: "answer", answer: "Enter", prompt: "Edit · billing.test.ts", step: 4 }))).toEqual(
      { text: "Answered api-1: Enter", detail: "Edit · billing.test.ts · plan step 4" },
    );
    expect(activityText(entry({ kind: "start", action: "create_session", target: "api" })).text).toBe(
      "Started a session in api",
    );
    expect(activityText(entry({ kind: "stop", action: "trash_session" })).text).toBe("Moved api-1 to the trash");
    expect(activityText(entry({ kind: "publish", action: "publish_branch", outcome: "auto, failed: x" }))).toEqual({
      text: "Published api-1",
      detail: "failed",
    });
    expect(activityText(entry({ kind: "plan", action: "set_plan", actor: "user (Laptop)", outcome: "ok" }))).toEqual({
      text: "Replaced the plan",
      detail: "by you",
    });
    expect(
      activityText(entry({ kind: "plan", action: "update_step", step: 3, detail: "done", outcome: "ok" })).text,
    ).toBe("Marked step 3: done");
    expect(activityText(entry({ kind: "answer", answer: "", undone: true })).detail).toBe("undone");
    expect(activityText(entry({ kind: "undo", action: "undo", actor: "user" })).text).toBe("Undid the answer in api-1");
  });
  it("keeps untrusted text as text", () => {
    const t = activityText(entry({ kind: "answer", answer: "<b>yes</b>", prompt: "<img src=x onerror=alert(1)>" }));
    expect(t.text).toBe("Answered api-1: <b>yes</b>");
    expect(t.detail).toBe("<img src=x onerror=alert(1)>");
  });
});
