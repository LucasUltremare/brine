// OSC 8 hyperlink: ESC ] 8 ; params ; URL, ended by BEL or ESC \.
// eslint-disable-next-line no-control-regex
const osc8 = /\x1b\]8;[^;\x07\x1b]*;(https:\/\/[^\x07\x1b]+)(?:\x07|\x1b\\)/g;
const plainURL = /https:\/\/[^\s\x07\x1b]+/g; // eslint-disable-line no-control-regex

/**
 * The sign-in link (an OAuth authorize URL) in a CLI's terminal output, or
 * null. Claude Code marks links with OSC 8, which carries the whole URL even
 * when the visible text wraps; plain text is the fallback. The last one wins,
 * in case the CLI prints a new link.
 */
export function signInLink(out: string): string | null {
  const pick = (urls: string[]) => urls.filter((u) => /\/oauth\/authorize\?/.test(u)).pop() ?? null;
  return (
    pick([...out.matchAll(osc8)].map((m) => m[1] ?? "")) ??
    pick([...out.replace(osc8, "").matchAll(plainURL)].map((m) => m[0]))
  );
}
