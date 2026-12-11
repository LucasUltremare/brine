import { describe, expect, it } from "vitest";
import { EXTRA_KEYS, withCtrl } from "./keys";

describe("withCtrl", () => {
  it("maps letters to control codes", () => {
    expect(withCtrl("c")).toBe("\x03");
    expect(withCtrl("C")).toBe("\x03");
    expect(withCtrl("[")).toBe("\x1b");
    expect(withCtrl(" ")).toBe("\x00");
  });
  it("leaves other input alone", () => {
    expect(withCtrl("1")).toBe("1");
    expect(withCtrl("ab")).toBe("ab");
  });
});

describe("EXTRA_KEYS", () => {
  it("has one modifier and unique ids", () => {
    expect(EXTRA_KEYS.filter((k) => !k.send)).toHaveLength(1);
    expect(new Set(EXTRA_KEYS.map((k) => k.id)).size).toBe(EXTRA_KEYS.length);
  });
});
