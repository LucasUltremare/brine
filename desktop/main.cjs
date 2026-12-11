// Saltbe Brine desktop app: the same web UI the daemon serves, in its own
// window, plus a menu bar (tray) icon with live sessions and a count of the
// ones that need you. It starts the daemon when it is not running; quitting
// the app leaves the daemon and its sessions running.
"use strict";

const { app, BrowserWindow, Menu, Tray, nativeImage, shell, session } = require("electron");
const { execFile } = require("node:child_process");
const http = require("node:http");
const path = require("node:path");
const { dataDir, isBrineURL, isExternalOK, searchPath, trayModel } = require("./lib.cjs");

const POLL_MS = 3000;
const env = { ...process.env, PATH: searchPath() };
const brineBin = process.env.BRINE_BIN || "brine";
const socket = path.join(dataDir(env), "brined.sock");

let win = null;
let tray = null;
let origin = "http://127.0.0.1:7433";
let signInLink = null;
let quitting = false;
let lastModel = null;

function brine(args) {
  return new Promise((resolve, reject) => {
    execFile(brineBin, args, { env, timeout: 30_000 }, (err, stdout, stderr) => {
      if (err) reject(new Error((stderr || err.message).trim()));
      else resolve(stdout.trim());
    });
  });
}

/** GET on the daemon's Unix socket (the computer's owner; no token needed). */
function api(p) {
  return new Promise((resolve, reject) => {
    const req = http.request({ socketPath: socket, path: p, method: "GET", timeout: 5000 }, (res) => {
      let body = "";
      res.setEncoding("utf8");
      res.on("data", (c) => (body += c));
      res.on("end", () => {
        if (res.statusCode !== 200) return reject(new Error(`HTTP ${res.statusCode}`));
        try {
          resolve(JSON.parse(body));
        } catch (e) {
          reject(e);
        }
      });
    });
    req.on("timeout", () => req.destroy(new Error("timeout")));
    req.on("error", reject);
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

function buildMenu(m) {
  const loginOn = app.getLoginItemSettings().openAtLogin;
  const sessions = m.items.length
    ? m.items.map((i) => ({ label: i.label, click: () => show(i.path) }))
    : [{ label: "No live sessions", enabled: false }];
  if (m.more) sessions.push({ label: `${m.more} more…`, click: () => show("/live") });
  return Menu.buildFromTemplate([
    { label: m.waiting ? `${m.waiting} waiting for you` : `${m.live} live`, enabled: false },
    { type: "separator" },
    ...sessions,
    { type: "separator" },
    { label: "Open Brine", click: () => show("/") },
    { label: "New session…", click: () => show("/") },
    { label: "Pair a phone…", click: () => show("/settings/devices") },
    { label: "Storage", click: () => show("/settings/storage") },
    { type: "separator" },
    {
      label: "Open at login",
      type: "checkbox",
      checked: loginOn,
      click: (item) => app.setLoginItemSettings({ openAtLogin: item.checked, openAsHidden: true }),
    },
    { label: "Quit Brine window (sessions keep running)", click: () => app.quit() },
  ]);
}

async function refresh() {
  let m;
  try {
    m = trayModel(await api("/api/v1/sessions"));
  } catch {
    m = { waiting: 0, live: 0, more: 0, items: [], offline: true };
  }
  const key = JSON.stringify(m);
  if (key === lastModel) return;
  lastModel = key;
  if (process.platform === "darwin") {
    tray.setTitle(m.waiting ? ` ${m.waiting}` : "");
    app.setBadgeCount(m.waiting);
  }
  tray.setToolTip(
    m.offline ? "Brine is not running" : m.waiting ? `Brine · ${m.waiting} waiting` : `Brine · ${m.live} live`,
  );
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
