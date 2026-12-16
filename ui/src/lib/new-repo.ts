// The name of a new GitHub repository (internal/orch/newrepo.go checks it again).

/** What was typed as GitHub would name it: spaces and other characters become dashes. */
export function repoNameFrom(typed: string): string {
  return typed
    .normalize("NFD")
    .replace(/[̀-ͯ]/g, "")
    .replace(/[^A-Za-z0-9_.-]+/g, "-")
    .slice(0, 100);
}

export function validRepoName(name: string): boolean {
  return /^[A-Za-z0-9_.-]{1,100}$/.test(name) && name !== "." && name !== ".." && !/\.(git|wiki)$/i.test(name);
}
