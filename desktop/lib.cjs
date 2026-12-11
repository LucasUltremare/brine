// Pure helpers for the desktop app (no Electron here, so they can be tested
// with plain `node --test`).
"use strict";

const os = require("node:os");
const path = require("node:path");

/** Brine's data folder, as the daemon computes it. */
function dataDir(env = process.env, platform = process.platform, home = os.homedir()) {
  if (env.BRINE_DATA_DIR) return env.BRINE_DATA_DIR;
  if (platform === "darwin") return path.join(home, "Library", "Application Support", "Brine");
  if (env.XDG_DATA_HOME) return path.join(env.XDG_DATA_HOME, "brine");
  return path.join(home, ".local", "share", "brine");
}

/**
 * PATH for the `brine` binary and the container runtime. Apps started from the
 * Finder get a minimal PATH, so the usual install folders are added.
 */
function searchPath(env = process.env, home = os.homedir()) {
  const extra = ["/opt/homebrew/bin", "/usr/local/bin", path.join(home, "go", "bin"), path.join(home, ".local", "bin")];
  const have = (env.PATH || "").split(path.delimiter).filter(Boolean);
  return [...have, ...extra.filter((d) => !have.includes(d))].join(path.delimiter);
}

/** Only pages of the local Brine may load in the window. */
function isBrineURL(url, origin) {
  try {
    return new URL(url).origin === origin;
  } catch {
    return false;
  }
}

/** Links that may open in the default browser: https only. */
function isExternalOK(url) {
  try {
    return new URL(url).protocol === "https:";
  } catch {
    return false;
  }
}

/**
 * What the menu bar shows for a list of sessions: a count of the ones that
 * need you and one line per live session, those first.
 */
function trayModel(sessions) {
  const live = (sessions || []).filter((s) => s && (s.status === "running" || s.status === "paused"));
  const rank = (s) => (s.attention === "waiting" ? 0 : s.attention === "done" ? 1 : 2);
  live.sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
  const waiting = live.filter((s) => s.attention === "waiting").length;
  const items = live.slice(0, 12).map((s) => ({
    name: s.name,
    label:
      s.attention === "waiting"
        ? `● ${s.name} — needs you`
        : s.attention === "done"
          ? `${s.name} — done`
          : s.status === "paused"
            ? `${s.name} — paused`
            : s.name,
    path: `/s/${encodeURIComponent(s.name)}`,
  }));
  return { waiting, live: live.length, more: Math.max(0, live.length - items.length), items };
}

module.exports = { dataDir, searchPath, isBrineURL, isExternalOK, trayModel };
