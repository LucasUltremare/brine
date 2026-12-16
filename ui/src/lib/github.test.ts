import { describe, expect, it } from "vitest";
import type { Account, GitHubAccount } from "./api";
import { githubAccounts, githubLabel, githubTwice, nextGitHubID } from "./github";

const acc = (id: string, login?: string): GitHubAccount => ({
  id,
  login,
  default: id === "github",
  connected_at: "2026-12-15T10:00:00Z",
});

describe("GitHub accounts", () => {
  it("come from the GitHub card", () => {
    const card = { id: "github", github: [acc("github", "octo")] } as Account;
    expect(githubAccounts([{ id: "claude" } as Account, card])).toHaveLength(1);
    expect(githubAccounts(null)).toEqual([]);
  });
  it("are named by user", () => {
    expect(githubLabel(acc("github", "octo"))).toBe("@octo");
    expect(githubLabel(acc("github"))).toBe("GitHub account");
  });
  it("get ids the server accepts", () => {
    expect(nextGitHubID([])).toBe("github");
    expect(nextGitHubID([acc("github")])).toMatch(/^github-[0-9a-f]{8}$/);
  });
  it("notice the same user signed in twice", () => {
    const list = [acc("github", "octo"), acc("github-00000001", "octo"), acc("github-00000002")];
    expect(list.map((a) => githubTwice(list, a))).toEqual([false, true, false]);
  });
});
