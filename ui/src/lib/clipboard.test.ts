import { describe, expect, it } from "vitest";
import { frames, osc52 } from "./clipboard";
import { filesIn } from "./files";

describe("osc52", () => {
  const b64 = (s: string) => btoa(String.fromCharCode(...new TextEncoder().encode(s)));
  it("reads a selection", () => {
    expect(osc52(`c;${b64("olá\nworld")}`)).toBe("olá\nworld");
    expect(osc52(`;${b64("x")}`)).toBe("x");
  });
  it("never answers a program that reads the clipboard", () => {
    expect(osc52("c;?")).toBeNull();
  });
  it("ignores what is not a selection", () => {
    expect(osc52("c;")).toBeNull();
    expect(osc52("nothing")).toBeNull();
    expect(osc52("c;***")).toBeNull();
    expect(osc52("c;" + "A".repeat(2 << 20))).toBeNull();
  });
});

describe("frames", () => {
  it("keeps every byte, in pieces the server takes", () => {
    const b = new Uint8Array(150_000).map((_, i) => i % 251);
    const f = frames(b);
    expect(Math.max(...f.map((x) => x.length))).toBeLessThanOrEqual(64 * 1024);
    expect(f.reduce((n, x) => n + x.length, 0)).toBe(b.length);
    expect(f[1]![0]).toBe(b[32 * 1024]);
    expect(frames(new Uint8Array())).toEqual([]);
  });
});

describe("filesIn", () => {
  const shot = new File(["x"], "image.png", { type: "image/png" });
  const data = (files: File[], text: string) => ({ files: files as unknown as FileList, getData: () => text });
  it("takes a screenshot", () => expect(filesIn(data([shot], ""))).toEqual([shot]));
  it("prefers text copied with a picture of it", () => expect(filesIn(data([shot], "a\tb"))).toEqual([]));
  it("takes dropped files whatever else there is", () => expect(filesIn(data([shot], "x"), true)).toEqual([shot]));
  it("takes nothing from plain text", () => expect(filesIn(data([], "x"))).toEqual([]));
});
