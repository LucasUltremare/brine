import { describe, expect, it } from "vitest";
import { alertFor, taskAlertFor, titleFor } from "./notify";

describe("notifications", () => {
  it("counts waiting things in the title", () => {
    expect(titleFor(0)).toBe("Brine");
    expect(titleFor(3)).toBe("(3) Brine");
  });

  it("says something only for waiting and done, unless muted", () => {
    expect(alertFor({ id: "s-1", name: "api-3", state: "waiting" }, [])?.title).toBe("api-3 needs you");
    expect(alertFor({ id: "s-1", name: "api-3", state: "done" }, [])?.title).toBe("api-3 is done");
    expect(alertFor({ id: "s-1", name: "api-3", state: "working" }, [])).toBeNull();
    expect(alertFor({ id: "s-1", name: "api-3", state: "waiting" }, ["s-1"])).toBeNull();
  });

  it("leaves a task's session to the task", () => {
    expect(alertFor({ id: "s-1", name: "api-3", state: "done", created_by: "task" }, [])).toBeNull();
    expect(alertFor({ id: "s-1", name: "api-3", state: "done", created_by: "user" }, [])).not.toBeNull();
  });

  it("says when a task is ready or needs the user, with its title only", () => {
    const e = { id: "t-1", title: "Fix login", status: "review", from: "running", session_id: "s-1" };
    expect(taskAlertFor(e, [])).toEqual({ title: "Fix login", body: "Ready for review." });
    expect(taskAlertFor({ ...e, status: "needs_you" }, [])?.body).toBe("Needs you.");
    expect(taskAlertFor({ ...e, status: "needs_you", error: "timed out" }, [])?.body).toBe("Timed out; it needs you.");
    expect(taskAlertFor({ ...e, from: "review" }, [])).toBeNull();
    expect(taskAlertFor({ ...e, status: "running", from: "queued" }, [])).toBeNull();
    expect(taskAlertFor(e, ["s-1"])).toBeNull();
  });
});
