import { describe, expect, it } from "vitest";
import { repoMatches } from "./github-repos";

const repo = { full_name: "AcmeCo/Brine-Server", description: "The Brine daemon", private: true };

describe("repoMatches", () => {
  it("matches every word in the name or description, ignoring case", () => {
    expect(repoMatches(repo, "")).toBe(true);
    expect(repoMatches(repo, "brine")).toBe(true);
    expect(repoMatches(repo, "acmeco daemon")).toBe(true);
    expect(repoMatches(repo, "  SERVER  ")).toBe(true);
  });
  it("rejects when any word is missing", () => {
    expect(repoMatches(repo, "brine web")).toBe(false);
    expect(repoMatches({ full_name: "a/b", private: false }, "daemon")).toBe(false);
  });
});
