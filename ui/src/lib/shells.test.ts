import { describe, expect, it } from "vitest";
import { isShellId, MAIN_TAB, PREVIEW_TAB, resolveTab, shellLabel, tabAfterClose } from "./shells";

describe("shell tabs", () => {
  it("recognises shell ids only", () => {
    expect(isShellId("sh-1")).toBe(true);
    expect(isShellId("sh-12")).toBe(true);
    for (const bad of ["main", "sh-0", "sh-123", "sh-1;x", "", "-t"]) expect(isShellId(bad)).toBe(false);
  });
  it("labels the first shell plainly and numbers the rest", () => {
    expect(shellLabel("sh-1")).toBe("shell");
    expect(shellLabel("sh-3")).toBe("shell 3");
  });
  it("picks the left neighbour after a close, else the CLI", () => {
    expect(tabAfterClose(["sh-1", "sh-2", "sh-3"], "sh-3")).toBe("sh-2");
    expect(tabAfterClose(["sh-1", "sh-2"], "sh-1")).toBe(MAIN_TAB);
    expect(tabAfterClose([], "sh-9")).toBe(MAIN_TAB);
  });
  it("falls back to the CLI when the active shell is gone", () => {
    expect(resolveTab(["sh-1"], "sh-1")).toBe("sh-1");
    expect(resolveTab(["sh-1"], "sh-2")).toBe(MAIN_TAB);
    expect(resolveTab([], MAIN_TAB)).toBe(MAIN_TAB);
  });
  it("keeps the preview tab, which is never a shell", () => {
    expect(resolveTab([], PREVIEW_TAB)).toBe(PREVIEW_TAB);
    expect(isShellId(PREVIEW_TAB)).toBe(false);
  });
});
