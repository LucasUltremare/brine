import { describe, expect, it } from "vitest";
import {
  backendLabel,
  contextLabel,
  memoryLabel,
  mergePull,
  modelName,
  pullPercent,
  pullStep,
  sortCatalog,
  verdictLabel,
  type CatalogModel,
  type ModelPull,
  type Verdict,
} from "./local-ai";

const pull = (p: Partial<ModelPull>): ModelPull => ({
  name: "qwen3:14b",
  state: "pulling",
  completed: 0,
  total: 0,
  started_at: "2026-12-15T10:00:00Z",
  updated_at: "2026-12-15T10:00:00Z",
  ...p,
});

describe("modelName", () => {
  it("accepts Ollama names and adds the default tag", () => {
    expect(modelName("qwen3:14b")).toBe("qwen3:14b");
    expect(modelName("  llama3.2 ")).toBe("llama3.2:latest");
    expect(modelName("hf.co/bartowski/Some-GGUF:Q4_K_M")).toBe("hf.co/bartowski/Some-GGUF:Q4_K_M");
    expect(modelName("library/gemma3")).toBe("library/gemma3:latest");
  });
  it("refuses what is not a model name", () => {
    for (const s of ["", ":14b", "qwen3:", "qwen3 14b", "a/../b", "-x", "a//b", "a:b:c", "x;rm", "a".repeat(201)])
      expect(modelName(s), s).toBeNull();
  });
});

describe("pull progress", () => {
  it("is a percentage once the size is known", () => {
    expect(pullPercent(pull({}))).toBeNull();
    expect(pullPercent(pull({ completed: 250, total: 1000 }))).toBe(25);
    expect(pullPercent(pull({ state: "done" }))).toBe(100);
  });
  it("says the step in words", () => {
    expect(pullStep(pull({ status: "pulling manifest" }))).toBe("Starting");
    expect(pullStep(pull({ status: "pulling 3f2a9c" }))).toBe("Downloading");
    expect(pullStep(pull({ status: "verifying sha256 digest" }))).toBe("Checking the download");
    expect(pullStep(pull({ state: "queued" }))).toBe("Waiting");
    expect(pullStep(pull({ state: "failed", error: "no space left" }))).toBe("Failed: no space left");
  });
});

describe("mergePull", () => {
  it("adds, replaces in place, and ignores stale events", () => {
    const a = pull({ name: "a:1" });
    const b = pull({ name: "b:1" });
    expect(mergePull([a], b)).toEqual([a, b]);
    const newer = { ...a, completed: 5, updated_at: "2026-12-15T10:00:05Z" };
    expect(mergePull([a, b], newer)).toEqual([newer, b]);
    expect(mergePull([newer, b], a)).toEqual([newer, b]);
    const retry = pull({ name: "a:1", started_at: "2026-12-15T11:00:00Z", updated_at: "2026-12-15T09:00:00Z" });
    expect(mergePull([newer], retry)).toEqual([retry]);
  });
});

describe("fit display", () => {
  const model = (name: string, verdict: Verdict, size: number): CatalogModel => ({
    name,
    title: name,
    kind: "general",
    installed: false,
    facts: { size_bytes: size, tools: true },
    fit: { verdict, why: "gpu", need_bytes: size, context: 32768 },
  });
  it("puts what runs well first, bigger first", () => {
    const got = sortCatalog([
      model("no", "no", 1),
      model("small", "good", 2),
      model("tight", "tight", 9),
      model("big", "good", 5),
    ]).map((m) => m.name);
    expect(got).toEqual(["big", "small", "tight", "no"]);
  });
  it("names verdicts, backends and context sizes", () => {
    expect(verdictLabel("good")).toBe("Runs well");
    expect(verdictLabel("tight")).toBe("At the limit");
    expect(verdictLabel("no")).toBe("Doesn't fit");
    expect(backendLabel("metal")).toBe("Apple GPU (Metal)");
    expect(backendLabel("cpu")).toBe("Processor only");
    expect(contextLabel(32768)).toBe("32K");
    expect(memoryLabel(36 * 1024 ** 3)).toBe("36 GB");
    expect(memoryLabel(1.5 * 1024 ** 3)).toBe("1.5 GB");
  });
});
