import { describe, expect, it } from "vitest";
import { Watermark } from "./watermark";

describe("Watermark", () => {
  it("pauses above high and resumes below low, once each", () => {
    const calls: string[] = [];
    const w = new Watermark(
      () => calls.push("pause"),
      () => calls.push("resume"),
      100,
      20,
    );
    w.writing(60);
    w.writing(60); // 120 > 100
    w.writing(10);
    expect(calls).toEqual(["pause"]);
    w.written(60); // 70
    expect(calls).toEqual(["pause"]);
    w.written(60); // 10 < 20
    expect(calls).toEqual(["pause", "resume"]);
    w.written(500);
    expect(calls).toEqual(["pause", "resume"]);
  });
});
