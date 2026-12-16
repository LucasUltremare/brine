import { describe, expect, it, vi } from "vitest";

vi.stubGlobal("window", { addEventListener: () => {} });
const { continueURL, timeLeft } = await import("./connect");

describe("a CLI's sign-in page", () => {
  it("counts down to the end of the request", () => {
    const now = Date.parse("2026-12-16T10:00:00Z");
    expect(timeLeft("2026-12-16T10:05:00Z", now)).toBe("5:00");
    expect(timeLeft("2026-12-16T10:00:09Z", now)).toBe("0:09");
    expect(timeLeft("2026-12-16T09:59:00Z", now)).toBe("0:00");
  });

  it("goes back to the CLI through the server, which holds the code", () => {
    expect(continueURL("abc123")).toBe("/oauth/continue?r=abc123");
    expect(continueURL("a&b=c")).toBe("/oauth/continue?r=a%26b%3Dc");
  });
});
