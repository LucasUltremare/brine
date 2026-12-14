// Notifications on this device: a count in the tab title (and app badge), an
// optional chime, system notifications while the tab is hidden, and Web Push
// (works with the app closed). All of it is per device and opt-in.
import { useEffect, useRef } from "react";
import { api } from "./api";
import { usePendingApprovals } from "./agent";
import { useFeed, useFeedEvent } from "./feed";
import { setPrefs, usePrefs, type Prefs } from "./prefs";

interface AttentionEvent {
  id: string;
  name: string;
  state: string;
  created_by?: string;
}

interface TaskEvent {
  id: string;
  title: string;
  status: string;
  from?: string;
  session_id: string;
  error?: string;
}

const BASE_TITLE = "Brine";

/** "(3) Brine" when three things need you; plain "Brine" otherwise. */
export function titleFor(n: number): string {
  return n > 0 ? `(${n}) ${BASE_TITLE}` : BASE_TITLE;
}

/** What a session event should say, or null when it says nothing. */
export function alertFor(e: AttentionEvent, mutes: readonly string[]): { title: string; body: string } | null {
  // A task's session: the task says it itself (taskAlertFor).
  if (!e?.id || !e.name || mutes.includes(e.id) || e.created_by === "task") return null;
  if (e.state === "waiting") return { title: `${e.name} needs you`, body: "It is waiting for your answer." };
  if (e.state === "done") return { title: `${e.name} is done`, body: "It finished its turn." };
  return null;
}

/** What a task event should say: only when it comes back for review or needs the user. */
export function taskAlertFor(e: TaskEvent, mutes: readonly string[]): { title: string; body: string } | null {
  if (!e?.id || !e.title || e.from === e.status || (e.session_id && mutes.includes(e.session_id))) return null;
  if (e.status === "review") return { title: e.title, body: "Ready for review." };
  if (e.status === "needs_you")
    return { title: e.title, body: e.error === "timed out" ? "Timed out; it needs you." : "Needs you." };
  return null;
}

let audio: AudioContext | null = null;

/** A soft two-note chime, made on the fly (no sound file). */
export function chime(): void {
  try {
    audio ??= new AudioContext();
    const t = audio.currentTime;
    for (const [i, f] of [660, 880].entries()) {
      const o = audio.createOscillator();
      const g = audio.createGain();
      o.type = "sine";
      o.frequency.value = f;
      g.gain.setValueAtTime(0.0001, t + i * 0.12);
      g.gain.exponentialRampToValueAtTime(0.12, t + i * 0.12 + 0.02);
      g.gain.exponentialRampToValueAtTime(0.0001, t + i * 0.12 + 0.35);
      o.connect(g).connect(audio.destination);
      o.start(t + i * 0.12);
      o.stop(t + i * 0.12 + 0.4);
    }
  } catch {
    /* no audio */
  }
}

function systemNotify(prefs: Prefs, title: string, body: string, url: string, tag: string): void {
  // With Web Push on, the service worker already shows it.
  if (!prefs.notify || prefs.push || document.visibilityState === "visible") return;
  if (!("Notification" in window) || Notification.permission !== "granted") return;
  const n = new Notification(title, { body, tag, icon: "/icons/icon-192.png" });
  n.onclick = () => {
    window.focus();
    history.pushState(null, "", url);
    window.dispatchEvent(new PopStateEvent("popstate"));
    n.close();
  };
}

/** Mounted once by the app while signed in. */
export function useNotifications(): void {
  const prefs = usePrefs();
  const ref = useRef(prefs);
  ref.current = prefs;
  const { sessions } = useFeed();
  const { list: approvals } = usePendingApprovals();

  let waiting = 0;
  for (const s of sessions.values())
    if (s.attention === "waiting" && s.status === "running" && !prefs.mutes.includes(s.id)) waiting++;
  const count = waiting + approvals.length;

  useEffect(() => {
    document.title = titleFor(count);
    const nav = navigator as Navigator & {
      setAppBadge?: (n: number) => Promise<void>;
      clearAppBadge?: () => Promise<void>;
    };
    if (count > 0) void nav.setAppBadge?.(count).catch(() => {});
    else void nav.clearAppBadge?.().catch(() => {});
  }, [count]);

  useFeedEvent("session.attention", (d) => {
    const e = d as AttentionEvent;
    const a = alertFor(e, ref.current.mutes);
    if (!a) return;
    if (ref.current.sound) chime();
    systemNotify(ref.current, a.title, a.body, `/s/${encodeURIComponent(e.name)}`, `s:${e.id}`);
  });
  useFeedEvent("task.changed", (d) => {
    const e = d as TaskEvent;
    const a = taskAlertFor(e, ref.current.mutes);
    if (!a) return;
    if (ref.current.sound) chime();
    systemNotify(ref.current, a.title, a.body, `/tasks/${encodeURIComponent(e.id)}`, `t:${e.id}`);
  });
  useFeedEvent("approval.requested", (d) => {
    const a = d as { id?: string; summary?: string };
    if (ref.current.sound) chime();
    systemNotify(ref.current, "Approval needed", a.summary ?? "The Brine agent is waiting for you.", "/", `a:${a.id}`);
  });
}

/** Asks for permission to show system notifications. */
export async function enableSystemNotifications(): Promise<boolean> {
  if (!("Notification" in window)) return false;
  const p = Notification.permission === "default" ? await Notification.requestPermission() : Notification.permission;
  setPrefs({ notify: p === "granted" });
  return p === "granted";
}

/** Why Web Push cannot work here, or "" when it can. */
export function pushUnavailable(): string {
  if (!window.isSecureContext) return "Web Push needs HTTPS (open Brine through Tailscale or a tunnel).";
  if (!("serviceWorker" in navigator) || !("PushManager" in window))
    return "This browser has no Web Push. On iPhone, add Brine to the Home Screen first.";
  return "";
}

function b64url(buf: ArrayBuffer | null): string {
  if (!buf) return "";
  let s = "";
  for (const b of new Uint8Array(buf)) s += String.fromCharCode(b);
  return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function fromB64url(s: string): Uint8Array<ArrayBuffer> {
  const pad = "=".repeat((4 - (s.length % 4)) % 4);
  const raw = atob((s + pad).replace(/-/g, "+").replace(/_/g, "/"));
  const out = new Uint8Array(new ArrayBuffer(raw.length));
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
  return out;
}

async function currentSub(): Promise<PushSubscription | null> {
  const reg = await navigator.serviceWorker.getRegistration();
  return (await reg?.pushManager.getSubscription()) ?? null;
}

/** Subscribes this browser to Web Push and registers it with Brine. */
export async function enablePush(mutes: string[]): Promise<void> {
  const why = pushUnavailable();
  if (why) throw new Error(why);
  if ((await Notification.requestPermission()) !== "granted") throw new Error("Notifications are blocked for Brine.");
  const { key, available } = await api.pushKey();
  if (!available || !key) throw new Error("Push is off on this Brine.");
  const reg = await navigator.serviceWorker.ready;
  let sub = await reg.pushManager.getSubscription();
  if (!sub) sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: fromB64url(key) });
  await api.pushSubscribe(
    { endpoint: sub.endpoint, p256dh: b64url(sub.getKey("p256dh")), auth: b64url(sub.getKey("auth")) },
    mutes,
  );
  setPrefs({ push: true });
}

export async function disablePush(): Promise<void> {
  const sub = await currentSub().catch(() => null);
  if (sub) {
    await api.pushUnsubscribe(sub.endpoint).catch(() => {});
    await sub.unsubscribe().catch(() => {});
  }
  setPrefs({ push: false });
}

export async function testPush(): Promise<void> {
  const sub = await currentSub();
  if (!sub) throw new Error("This browser is not subscribed.");
  await api.pushTest(sub.endpoint);
}

/** Mutes or unmutes a session on this device (and in its Web Push). */
export async function setMuted(prefs: Prefs, session: string, muted: boolean): Promise<void> {
  const mutes = muted ? [...new Set([...prefs.mutes, session])] : prefs.mutes.filter((m) => m !== session);
  setPrefs({ mutes });
  if (prefs.push) {
    const sub = await currentSub().catch(() => null);
    if (sub) await api.pushMutes(sub.endpoint, mutes);
  }
}
