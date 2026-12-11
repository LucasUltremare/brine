import { describe, expect, it } from "vitest";
import { brineRunning, DEFAULT_RULE, ruleFor, ruleSummary, stepLimit } from "./agent-rules";
import type { AgentInfo } from "./api";
import type { Session, SessionMap } from "./sessions";

const info = (rules: AgentInfo["rules"]): AgentInfo => ({
  mode: "assist",
  mcp_enabled: true,
  pending: 0,
  default_push: {},
  rules,
});

describe("ruleFor", () => {
  it("falls back to the default when nothing is set", () => {
    expect(ruleFor(null, "p-1")).toEqual(DEFAULT_RULE);
    expect(ruleFor(info({}), "p-1")).toEqual({ sessions: "allow", max_running: 0 });
    expect(ruleFor(info({ "p-1": { sessions: "never", max_running: 0 } }), "p-1").sessions).toBe("never");
  });
});

describe("stepLimit", () => {
  it("stays between 0 (no limit) and the server's bound", () => {
    expect(stepLimit(0, -1)).toBe(0);
    expect(stepLimit(0, 1)).toBe(1);
    expect(stepLimit(3, -1)).toBe(2);
    expect(stepLimit(50, 1)).toBe(50);
  });
});

describe("brineRunning", () => {
  const s = (id: string, project_id: string, created_by: Session["created_by"], status: Session["status"]) =>
    [id, { id, project_id, created_by, status } as Session] as const;
  const map: SessionMap = new Map([
    s("a", "p-1", "orchestrator", "running"),
    s("b", "p-1", "orchestrator", "paused"),
    s("c", "p-1", "orchestrator", "stopped"),
    s("d", "p-1", "user", "running"),
    s("e", "p-2", "orchestrator", "creating"),
  ]);
  it("counts only active sessions Brine started in the project", () => {
    expect(brineRunning(map, "p-1")).toBe(2);
    expect(brineRunning(map, "p-2")).toBe(1);
    expect(brineRunning(map, "p-3")).toBe(0);
  });
});

describe("ruleSummary", () => {
  it("says what the rule does in a few words", () => {
    expect(ruleSummary(DEFAULT_RULE, 0)).toBe("allowed");
    expect(ruleSummary(DEFAULT_RULE, 2)).toBe("2 running");
    expect(ruleSummary({ sessions: "never", max_running: 3 }, 1)).toBe("not allowed");
    expect(ruleSummary({ sessions: "ask", max_running: 0 }, 0)).toBe("asks first");
    expect(ruleSummary({ sessions: "allow", max_running: 3 }, 1)).toBe("1 of 3 running");
    expect(ruleSummary({ sessions: "ask", max_running: 2 }, 2)).toBe("asks first · 2 of 2 running");
  });
});
