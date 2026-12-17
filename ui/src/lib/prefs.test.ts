import { describe, expect, it } from "vitest";
import { parsePrefs, THEME_IDS, themeColor } from "./prefs";

describe("prefs", () => {
  it("keeps a saved theme it knows", () => {
    for (const t of THEME_IDS) expect(parsePrefs(JSON.stringify({ theme: t })).theme).toBe(t);
  });

  it("falls back to graphite for a missing or unknown theme", () => {
    expect(parsePrefs(null).theme).toBe("graphite");
    expect(parsePrefs(JSON.stringify({ theme: "contrast" })).theme).toBe("graphite");
    expect(parsePrefs(JSON.stringify({ termFontSize: 15 })).termFontSize).toBe(15);
    expect(parsePrefs(null).taskCli).toBe("claude");
    expect(parsePrefs(JSON.stringify({ taskCli: "codex" })).taskCli).toBe("codex");
    expect(parsePrefs(JSON.stringify({ taskCli: "shell" })).taskCli).toBe("claude");
  });

  it("keeps a saved language it knows, and forgets one it does not", () => {
    for (const l of ["auto", "en", "pt-BR", "fr", "es"])
      expect(parsePrefs(JSON.stringify({ language: l })).language).toBe(l);
    expect(parsePrefs(JSON.stringify({ language: "xx" })).language).toBe("auto");
    expect(parsePrefs(null).language).toBe("auto");
  });

  it("has a browser colour for every theme", () => {
    for (const t of THEME_IDS) expect(themeColor(t)).toMatch(/^#[0-9a-f]{6}$/);
  });
});
