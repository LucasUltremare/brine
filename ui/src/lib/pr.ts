/** Longest title the server accepts. */
export const PR_TITLE_MAX = 256;

/** Why a pull request title cannot be used, or null when it can. */
export function prTitleProblem(title: string): string | null {
  const t = title.trim();
  if (!t) return "Give it a title.";
  if (/[\r\n]/.test(t)) return "The title is one line.";
  if (t.length > PR_TITLE_MAX) return `The title is over ${PR_TITLE_MAX} characters.`;
  return null;
}

/** "#12" for a GitHub pull request link; the link itself otherwise. */
export function prLabel(url: string): string {
  const m = /\/pull\/(\d+)\/?$/.exec(url);
  return m ? `#${m[1]}` : url;
}

/** Only GitHub pull request links are shown as links. */
export function isPRUrl(url: string | undefined | null): url is string {
  return !!url && /^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/pull\/\d+$/.test(url);
}
