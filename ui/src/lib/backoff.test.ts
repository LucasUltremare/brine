import { describe, expect, it } from "vitest";
import { backoff } from "./backoff";

describe("backoff", () => {
  it("doubles and caps", () => {
    const mid = () => 0.5;
    expect(backoff(0, mid)).toBe(500);
    expect(backoff(1, mid)).toBe(1000);
    expect(backoff(3, mid)).toBe(4000);
    expect(backoff(20, mid)).toBe(10_000);
  });
  it("stays within jitter bounds", () => {
    expect(backoff(2, () => 0)).toBe(1600);
    expect(backoff(2, () => 1)).toBe(2400);
  });
});
