import type { Account, GitHubAccount } from "./api";

// Several GitHub accounts (internal/accounts/github.go).

/** The connected GitHub accounts; the default one is marked. */
export function githubAccounts(list: Account[] | null): GitHubAccount[] {
  return list?.find((a) => a.id === "github")?.github ?? [];
}

/** "@octocat", or what to call an account whose user name is not known yet. */
export function githubLabel(a: GitHubAccount): string {
  return a.login ? `@${a.login}` : "GitHub account";
}

/** The sign-in to run for one more account: the first one is "github". */
export function nextGitHubID(accounts: GitHubAccount[]): string {
  if (accounts.length === 0) return "github";
  const b = crypto.getRandomValues(new Uint8Array(4));
  return `github-${[...b].map((x) => x.toString(16).padStart(2, "0")).join("")}`;
}

/** Whether an earlier account in the list is the same GitHub user. */
export function githubTwice(accounts: GitHubAccount[], a: GitHubAccount): boolean {
  const first = accounts.find((x) => !!x.login && x.login === a.login);
  return !!first && first.id !== a.id;
}
