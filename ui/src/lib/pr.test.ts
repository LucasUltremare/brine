import { describe, expect, it } from "vitest";
import { isPRUrl, PR_TITLE_MAX, prLabel, prTitleProblem } from "./pr";

describe("prTitleProblem", () => {
  it("accepts a plain title", () => {
    expect(prTitleProblem("  Fix flaky replay test ")).toBeNull();
  });
  it("refuses empty, multi-line and too long titles", () => {
    expect(prTitleProblem("   ")).toMatch(/title/i);
    expect(prTitleProblem("a\nb")).toMatch(/one line/);
    expect(prTitleProblem("x".repeat(PR_TITLE_MAX + 1))).toMatch(/over/);
    expect(prTitleProblem("x".repeat(PR_TITLE_MAX))).toBeNull();
  });
});

describe("prLabel / isPRUrl", () => {
  it("labels pull request links by number", () => {
    expect(prLabel("https://github.com/o/r/pull/128")).toBe("#128");
    expect(prLabel("https://example.com/x")).toBe("https://example.com/x");
  });
  it("only trusts GitHub pull request links", () => {
    expect(isPRUrl("https://github.com/o/r/pull/9")).toBe(true);
    expect(isPRUrl("javascript:alert(1)")).toBe(false);
    expect(isPRUrl("https://github.com.evil.io/o/r/pull/9")).toBe(false);
    expect(isPRUrl("")).toBe(false);
    expect(isPRUrl(undefined)).toBe(false);
  });
});
