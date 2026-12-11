import { describe, expect, it } from "vitest";
import { deletesIn } from "./sessions";

describe("deletesIn", () => {
  const now = Date.parse("2026-12-11T12:00:00Z");
  it("counts down the days the trash keeps a session", () => {
    expect(deletesIn("2026-12-11T12:00:00Z", 7, now)).toBe("deletes in 7 days");
    expect(deletesIn("2026-12-05T13:00:00Z", 7, now)).toBe("deletes in 2 days");
    expect(deletesIn("2026-12-04T20:00:00Z", 7, now)).toBe("deletes in 8 h");
    expect(deletesIn("2026-12-04T12:30:00Z", 7, now)).toBe("deletes soon");
  });
});
