import { describe, expect, it } from "vitest";
import { alertFor, titleFor } from "./notify";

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
});
