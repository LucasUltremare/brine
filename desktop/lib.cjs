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
 * Text from the daemon made safe for a menu label: no control or invisible
 * characters (no bidi tricks, no newlines), one line, at most max characters.
 */
function clean(v, max = 40) {
  let s = String(v ?? "")
    .replace(/[\p{C}\p{Zl}\p{Zp}]+/gu, " ")
    .replace(/\s+/g, " ")
    .trim();
  const chars = Array.from(s);
  if (chars.length > max)
    s =
      chars
        .slice(0, Math.max(1, max - 1))
        .join("")
        .trimEnd() + "…";
  return s;
}

/** Bytes as people read them: 41.8 GB. */
function formatBytes(n) {
  const b = Math.max(0, Number(n) || 0);
  if (b >= 1e9) return `${(b / 1e9).toFixed(1)} GB`;
  if (b >= 1e6) return `${Math.round(b / 1e6)} MB`;
  if (b >= 1e3) return `${Math.round(b / 1e3)} KB`;
  return `${b} B`;
}

/** "2 min", like the session cards (no "ago": the line is about the wait). */
function since(iso, now = Date.now()) {
  const t = Date.parse(iso || "");
  if (Number.isNaN(t)) return "";
  const s = Math.max(0, (now - t) / 1000);
  if (s < 60) return "just now";
  if (s < 3600) return `${Math.floor(s / 60)} min`;
  if (s < 48 * 3600) return `${Math.floor(s / 3600)} h`;
  return `${Math.floor(s / 86400)} days`;
}

const CLI_LABEL = {
  claude: "Claude Code",
  codex: "Codex",
  gemini: "Gemini CLI",
  antigravity: "Antigravity",
  shell: "Shell",
};

/** The permission prompt a session waits on, as the mockup shows it ("Bash: npm run migrate"). */
function activityLine(a) {
  if (!a || typeof a.tool !== "string" || !a.tool) return "";
  const tool = a.tool.startsWith("mcp__") ? a.tool.split("__").slice(1).join(" ") : a.tool;
  return clean(a.detail ? `${tool}: ${a.detail}` : tool, 60);
}

/** Identifies a prompt, so an answer goes only to the prompt the menu showed. */
function activityKey(a) {
  return a && a.tool ? `${a.tool}\u0000${a.detail || ""}` : "";
}

/** The state chip of a live session, as the web UI labels it. */
function chipLabel(s) {
  if (s.status === "paused") return "Paused";
  if (s.attention === "waiting") return "Waiting for you";
  if (s.attention === "done") return "Done";
  if (s.attention === "working") return "Working";
  return s.cli === "shell" ? "Live" : "Running";
}

const MAX_ROWS = 12;

/**
 * What the menu bar shows (docs/design/menubar.html): the sessions that wait
 * for you (with their prompt, to allow or deny), the live ones, the finished
 * ones, autopilot and storage. Inputs are the daemon's answers; agent and
 * usage may be null when not available.
 */
function trayModel(sessions, { agent = null, usage = null, host = "", now = Date.now() } = {}) {
  const valid = (sessions || []).filter((s) => s && typeof s.name === "string" && s.name);
  const live = valid.filter((s) => s.status === "running" || s.status === "paused");
  live.sort((a, b) => a.name.localeCompare(b.name));
  const isWaiting = (s) => s.status === "running" && s.attention === "waiting";
  const isDone = (s) => s.status === "running" && s.attention === "done";
  const row = (s) => ({
    id: String(s.id || s.name),
    name: clean(s.name),
    state: chipLabel(s),
    path: `/s/${encodeURIComponent(s.name)}`,
  });
  const waitingAll = live.filter(isWaiting);
  const waiting = waitingAll.slice(0, MAX_ROWS).map((s) => {
    const act = s.activity && s.activity.tool ? s.activity : null;
    const sub = [CLI_LABEL[s.cli] || clean(s.cli, 20), clean(s.project, 30), since(s.attention_at, now)];
    return {
      ...row(s),
      sub: sub.filter(Boolean).join(" · "),
      // Without a known prompt (CLIs without hooks) there is nothing to allow: open it instead.
      prompt: act ? activityLine(act) : "",
      key: act ? activityKey(act) : "",
    };
  });
  const rest = live.filter((s) => !isWaiting(s) && !isDone(s));
  const done = live.filter(isDone);
  const shown = Math.max(0, MAX_ROWS - waiting.length);
  const working = rest.slice(0, shown).map(row);
  const finished = done
    .slice(0, Math.max(0, shown - working.length))
    .map((s) => ({ ...row(s), branch: clean(s.branch, 60) }));
  const more = waitingAll.length + rest.length + done.length - waiting.length - working.length - finished.length;
  return {
    host: clean(String(host || "").replace(/\.local$/, ""), 30),
    live: live.length,
    waitingCount: waitingAll.length,
    waiting,
    working,
    workingCount: rest.length,
    done: finished,
    doneCount: done.length,
    more,
    autopilot: agent && agent.mode === "autopilot" ? { pending: Math.max(0, Number(agent.pending) || 0) } : null,
    storage:
      usage && Number(usage.total) > 0
        ? {
            used: formatBytes(usage.total),
            reclaim: formatBytes((Number(usage.trash) || 0) + (Number(usage.spares) || 0)),
          }
        : null,
  };
}

/**
 * The menu for a model, as plain data: Electron menu items whose clicks are
 * named actions ({ do: "open", path } and so on) that main.cjs carries out.
 */
function menuSpec(m, { openAtLogin = false } = {}) {
  const out = [];
  const sep = () => out.push({ type: "separator" });
  const head = (label) => out.push({ label, enabled: false });
  if (m.offline) {
    head("Brine is not running");
    out.push({ label: "Open Brine", action: { do: "open", path: "/" } });
  } else {
    head(`Brine${m.host ? ` · ${m.host}` : ""} · ${m.live} live`);
    out.push({ label: "Settings…", action: { do: "open", path: "/settings" } });
    if (m.autopilot) {
      sep();
      head(
        m.autopilot.pending
          ? `Autopilot is running · ${m.autopilot.pending} waiting for approval`
          : "Autopilot is running",
      );
      out.push({ label: "Stop autopilot", action: { do: "stop-autopilot" } });
    }
    for (const w of m.waiting) {
      sep();
      const open = { do: "open", path: w.path };
      out.push({ label: `${w.name} — Waiting for you`, action: open });
      if (w.sub) head(w.sub);
      if (w.prompt) {
        head(w.prompt);
        const ask = { id: w.id, name: w.name, key: w.key };
        out.push({ label: "Allow", action: { do: "answer", allow: true, ...ask } });
        out.push({ label: "Deny", action: { do: "answer", allow: false, ...ask } });
      }
      out.push({ label: "Open", action: open });
    }
    sep();
    if (!m.live) head("No live sessions");
    if (m.workingCount) head(`Live · ${m.workingCount}`);
    for (const s of m.working) out.push({ label: `${s.name} — ${s.state}`, action: { do: "open", path: s.path } });
    if (m.doneCount) {
      head(`Done · ${m.doneCount}`);
      for (const s of m.done) {
        out.push({
          label: `${s.name} — Done`,
          submenu: [
            { label: "Open", action: { do: "open", path: s.path } },
            { label: "Publish…", action: { do: "publish", id: s.id, name: s.name, branch: s.branch } },
          ],
        });
      }
    }
    if (m.more) out.push({ label: `${m.more} more…`, action: { do: "open", path: "/live" } });
  }
  sep();
  out.push({ label: "New session…", action: { do: "new-session" } });
  out.push({ label: "Open Brine", action: { do: "open", path: "/" } });
  out.push({ label: "Pair a phone…", action: { do: "open", path: "/settings/devices" } });
  if (m.storage) {
    sep();
    head(`${m.storage.used} used by Brine`);
    out.push({ label: `Clean up · ${m.storage.reclaim}…`, action: { do: "open", path: "/settings/storage" } });
  }
  sep();
  out.push({ label: "Open at login", type: "checkbox", checked: openAtLogin, action: { do: "login-item" } });
  out.push({ label: "Quit Brine window (sessions keep running)", action: { do: "quit" } });
  return out.map(escapeLabels);
}

/** On Windows and Linux "&" marks a mnemonic in a menu label: a literal one is doubled. */
function escapeLabels(item) {
  const o = { ...item };
  if (typeof o.label === "string") o.label = o.label.replace(/&/g, "&&");
  if (o.submenu) o.submenu = o.submenu.map(escapeLabels);
  return o;
}

/** The text of a daemon error, safe to show in a dialog. */
function errorText(e) {
  return clean(e && e.message ? e.message : e, 200) || "Something went wrong";
}

module.exports = {
  dataDir,
  searchPath,
  isBrineURL,
  isExternalOK,
  clean,
  formatBytes,
  since,
  activityLine,
  activityKey,
  trayModel,
  menuSpec,
  errorText,
};
