import { describe, expect, it } from "vitest";
import { cubeFaces, mix } from "./color";

describe("colour helpers", () => {
  it("mixes linearly and clamps", () => {
    expect(mix("#000000", "#ffffff", 0)).toBe("#000000");
    expect(mix("#000000", "#ffffff", 1)).toBe("#ffffff");
    expect(mix("#000000", "#ffffff", 0.5)).toBe("#808080");
    expect(mix("#000000", "#ffffff", 7)).toBe("#ffffff");
  });

  it("rejects malformed colours", () => {
    expect(() => mix("red", "#ffffff", 0.5)).toThrow();
  });

  it("makes the top face lighter and the right face darker", () => {
    const { top, left, right } = cubeFaces("#22c3ee");
    const lum = (h: string) => Number.parseInt(h.slice(1), 16);
    expect(left).toBe("#22c3ee");
    expect(lum(top)).toBeGreaterThan(lum(left));
    expect(lum(right)).toBeLessThan(lum(left));
  });
});
