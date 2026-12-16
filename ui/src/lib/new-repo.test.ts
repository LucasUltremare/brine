import { describe, expect, it } from "vitest";
import { repoNameFrom, validRepoName } from "./new-repo";

describe("repoNameFrom", () => {
  it("makes what was typed a repository name", () => {
    expect(repoNameFrom("Loja da Praça")).toBe("Loja-da-Praca");
    expect(repoNameFrom("my_app.js")).toBe("my_app.js");
    expect(repoNameFrom("a / b")).toBe("a-b");
    expect(repoNameFrom("x".repeat(120))).toHaveLength(100);
  });
  it("lets a word be followed by another while typing", () => {
    expect(repoNameFrom("my ")).toBe("my-");
  });
});

describe("validRepoName", () => {
  it("refuses what GitHub does not take", () => {
    expect(["my-app", ".github", "a_b.c"].every(validRepoName)).toBe(true);
    expect(["", ".", "..", "a b", "a/b", "x.git", "x.wiki"].some(validRepoName)).toBe(false);
  });
});
