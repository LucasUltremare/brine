// Saltbe Brine desktop app: the same web UI the daemon serves, in its own
// window, plus a menu bar (tray) icon with live sessions and a count of the
// ones that need you. It starts the daemon when it is not running; quitting
// the app leaves the daemon and its sessions running.
"use strict";

const { app, BrowserWindow, Menu, Tray, dialog, nativeImage, shell, session } = require("electron");
const { execFile } = require("node:child_process");
const http = require("node:http");
const os = require("node:os");
const path = require("node:path");
const {
  activityKey,
  dataDir,
  errorText,
  isBrineURL,
  isExternalOK,
  menuSpec,
  searchPath,
  trayModel,
} = require("./lib.cjs");

const POLL_MS = 3000;
const USAGE_MS = 60_000; // disk usage is not free to compute (the daemon caches it a minute)
const env = { ...process.env, PATH: searchPath() };
const brineBin = process.env.BRINE_BIN || "brine";
const socket = path.join(dataDir(env), "brined.sock");

let win = null;
let tray = null;
let origin = "http://127.0.0.1:7433";
let signInLink = null;
let quitting = false;
let lastModel = null;
let usage = null;
let usageAt = 0;
let busy = false; // an action from the menu is running

function brine(args) {
  return new Promise((resolve, reject) => {
    execFile(brineBin, args, { env, timeout: 30_000 }, (err, stdout, stderr) => {
      if (err) reject(new Error((stderr || err.message).trim()));
      else resolve(stdout.trim());
    });
  });
}

/**
 * A call to the daemon over its Unix socket (the computer's owner; no token
 * needed, and nothing leaves this computer). The daemon audits every change.
 */
function api(p, method = "GET", body = undefined, timeout = 5000) {
  return new Promise((resolve, reject) => {
    const data = body === undefined ? null : JSON.stringify(body);
    const headers = data ? { "Content-Type": "application/json", "Content-Length": Buffer.byteLength(data) } : {};
    const req = http.request({ socketPath: socket, path: p, method, headers, timeout }, (res) => {
      let text = "";
      res.setEncoding("utf8");
      res.on("data", (c) => (text += c));
      res.on("end", () => {
        let json = null;
        try {
          json = text ? JSON.parse(text) : null;
        } catch {
          // not JSON: reported below by status
        }
        if (res.statusCode < 200 || res.statusCode > 299) {
          return reject(new Error((json && typeof json.error === "string" && json.error) || `HTTP ${res.statusCode}`));
        }
        resolve(json);
      });
    });
    req.on("timeout", () => req.destroy(new Error("Brine did not answer in time")));
    req.on("error", reject);
    if (data) req.write(data);
    req.end();
  });
}

async function connect() {
  await brine(["start"]); // no-op when the daemon already runs
  signInLink = await brine(["ui"]); // http://127.0.0.1:7433/auth#t=…
  origin = new URL(signInLink).origin;
}

function show(p) {
  if (!win) createWindow(p);
  else {
    if (p) void win.loadURL(origin + p);
    win.show();
    win.focus();
  }
}

function createWindow(p) {
  win = new BrowserWindow({
    width: 1280,
    height: 820,
    minWidth: 380,
    minHeight: 520,
    title: "Brine",
    backgroundColor: "#0f0f10",
    show: false,
    paintWhenInitiallyHidden: true,
    webPreferences: { contextIsolation: true, nodeIntegration: false, sandbox: true, spellcheck: false },
  });
  win.webContents.setUserAgent(`${win.webContents.getUserAgent()} BrineDesktop/${app.getVersion()}`);
  // Electron has no right-click menu of its own.
  win.webContents.on("context-menu", (_e, p) => {
    const items = [];
    if (p.selectionText) items.push({ role: "copy" });
    if (p.isEditable) items.push({ role: "cut" }, { role: "paste" }, { role: "selectAll" });
    if (items.length) Menu.buildFromTemplate(items).popup({ window: win });
  });
  // The window shows only the local Brine; any other link goes to the browser.
  win.webContents.setWindowOpenHandler(({ url }) => {
    if (isBrineURL(url, origin)) show(new URL(url).pathname);
    else if (isExternalOK(url)) void shell.openExternal(url);
    return { action: "deny" };
  });
  win.webContents.on("will-navigate", (e, url) => {
    if (!isBrineURL(url, origin)) {
      e.preventDefault();
      if (isExternalOK(url)) void shell.openExternal(url);
    }
  });
  // BRINE_DESKTOP_NO_SHOW=1 keeps the window off screen (for automated checks).
  win.once("ready-to-show", () => process.env.BRINE_DESKTOP_NO_SHOW !== "1" && win.show());
  // Closing hides: the page keeps running, so its notifications still arrive.
  win.on("close", (e) => {
    if (!quitting) {
      e.preventDefault();
      win.hide();
    }
  });
  win.on("closed", () => (win = null));
  // Sign in once with the owner link, then go where we were asked.
  void win.loadURL(signInLink).then(() => {
    if (p && p !== "/") setTimeout(() => win && win.loadURL(origin + p), 800);
  });
}

function trayIcon() {
  const img = nativeImage.createFromPath(path.join(__dirname, "assets", "trayTemplate.png"));
  if (process.platform === "darwin") img.setTemplateImage(true);
  return img;
}

/** Turns the menu spec from lib.cjs into an Electron menu; its actions run here. */
function toTemplate(items) {
  return items.map((i) => {
    const { action, submenu, ...item } = i;
    if (submenu) item.submenu = toTemplate(submenu);
    if (action) item.click = (menuItem) => void run(action, menuItem);
    return item;
  });
}

function buildMenu(m) {
  return Menu.buildFromTemplate(toTemplate(menuSpec(m, { openAtLogin: app.getLoginItemSettings().openAtLogin })));
}

function fail(title, e) {
  void dialog.showMessageBox({ type: "warning", message: title, detail: errorText(e), buttons: ["OK"] });
}

async function run(a, menuItem) {
  switch (a.do) {
    case "open":
      return show(a.path);
    case "new-session":
      return show("/?new=1");
    case "login-item":
      return app.setLoginItemSettings({ openAtLogin: menuItem.checked, openAsHidden: true });
    case "quit":
      return app.quit();
  }
  // The rest change something: one at a time, then the menu refreshes.
  if (busy) return;
  busy = true;
  try {
    if (a.do === "answer") await answer(a);
    else if (a.do === "stop-autopilot") await stopAutopilot();
    else if (a.do === "publish") await publish(a);
  } finally {
    busy = false;
    lastModel = null;
    void refresh();
  }
}

/** Allow or Deny, but only if the session still waits on the prompt the menu showed. */
async function answer(a) {
  const id = encodeURIComponent(a.id);
  try {
    const list = await api("/api/v1/sessions"); // the list carries attention and the prompt
    const s = (Array.isArray(list) ? list : []).find((x) => x && x.id === a.id);
    if (!s || s.attention !== "waiting" || !a.key || activityKey(s.activity) !== a.key) {
      await dialog.showMessageBox({
        type: "info",
        message: `${a.name} is no longer waiting on that prompt`,
        detail: "Nothing was sent. Open the session to see what it asks now.",
        buttons: ["OK"],
      });
      return;
    }
    await api(`/api/v1/sessions/${id}/answer`, "POST", { allow: a.allow });
  } catch (e) {
    fail(`Could not ${a.allow ? "allow" : "deny"} in ${a.name}`, e);
  }
}

async function stopAutopilot() {
  try {
    await api("/api/v1/agent", "PUT", { mode: "assist" }); // the default: stopping and publishing ask again
  } catch (e) {
    fail("Could not stop autopilot", e);
  }
}

async function publish(a) {
  const { response } = await dialog.showMessageBox({
    type: "question",
    message: `Publish ${a.name}?`,
    detail: a.branch
      ? `Pushes the branch ${a.branch} to the project's remote.`
      : "Pushes its branch to the project's remote.",
    buttons: ["Publish", "Cancel"],
    defaultId: 0,
    cancelId: 1,
  });
  if (response !== 0) return;
  try {
    await api(`/api/v1/sessions/${encodeURIComponent(a.id)}/publish`, "POST", {}, 120_000);
    await dialog.showMessageBox({ type: "info", message: `${a.name} is published`, buttons: ["OK"] });
  } catch (e) {
    fail(`Could not publish ${a.name}`, e);
  }
}

let refreshing = false;

async function refresh() {
  if (refreshing) return;
  refreshing = true;
  let m;
  try {
    const sessions = await api("/api/v1/sessions");
    const agent = await api("/api/v1/agent").catch(() => null); // no orchestrator: no autopilot
    if (Date.now() - usageAt > USAGE_MS) {
      usageAt = Date.now();
      // In the background: the next refresh shows it.
      void api("/api/v1/storage", "GET", undefined, 30_000)
        .then((u) => (usage = u))
        .catch(() => {});
    }
    m = trayModel(sessions, { agent, usage, host: os.hostname() });
  } catch {
    m = { offline: true, live: 0, waitingCount: 0 };
  } finally {
    refreshing = false;
  }
  const key = JSON.stringify(m);
  if (key === lastModel) return;
  lastModel = key;
  const n = m.waitingCount;
  if (process.platform === "darwin") {
    tray.setTitle(n ? ` ${n}` : "");
    app.setBadgeCount(n);
  }
  tray.setToolTip(m.offline ? "Brine is not running" : n ? `Brine · ${n} waiting` : `Brine · ${m.live} live`);
  tray.setContextMenu(buildMenu(m));
}

if (!app.requestSingleInstanceLock()) {
  app.quit();
} else {
  app.on("second-instance", () => show());
  app.on("before-quit", () => (quitting = true));
  app.on("activate", () => show());
  app.on("window-all-closed", () => {}); // keep the menu bar icon

  app.whenReady().then(async () => {
    app.setName("Brine");
    // The page may only ask for notifications (and the clipboard, for paste).
    session.defaultSession.setPermissionRequestHandler((wc, perm, cb, details) => {
      cb(
        isBrineURL(details.requestingUrl || wc.getURL(), origin) &&
          ["notifications", "clipboard-read", "clipboard-sanitized-write"].includes(perm),
      );
    });
    tray = new Tray(trayIcon());
    tray.setToolTip("Brine · starting…");
    tray.setContextMenu(Menu.buildFromTemplate([{ label: "Starting Brine…", enabled: false }]));
    try {
      await connect();
    } catch (e) {
      console.error("brine could not start:", e.message);
      tray.setContextMenu(
        Menu.buildFromTemplate([
          { label: "Brine could not start", enabled: false },
          { label: String(e.message).slice(0, 120), enabled: false },
          { label: "Quit", click: () => app.quit() },
        ]),
      );
      return;
    }
    const hidden = app.getLoginItemSettings().wasOpenedAsHidden || process.argv.includes("--hidden");
    if (!hidden) show();
    await refresh();
    setInterval(() => void refresh(), POLL_MS);
  });
}
