import { Component, useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { api, ApiError } from "../lib/api";
import { backoff } from "../lib/backoff";
import {
  choosePort,
  FRAME_SANDBOX,
  PHONE_WIDTH,
  previewMessage,
  readFrameMessage,
  rememberedPort,
  rememberedWidth,
  rememberPort,
  rememberWidth,
  stateOf,
  type PreviewInfo,
  type PreviewState,
  type PreviewWidth,
} from "../lib/preview";
import type { Session } from "../lib/sessions";
import { Icon } from "./icons";

/** How long a page may take before the pane offers to reload it. */
const SLOW_MS = 20_000;
/** How often the port list is refreshed while the site shows. */
const REFRESH_MS = 10_000;

/** The session's web server in a sandboxed frame, with what to do when it is not there. */
export function PreviewPane({ session, onError }: { session: Session; onError: (m: string) => void }) {
  const [info, setInfo] = useState<PreviewInfo | null>(null);
  const [port, setPort] = useState<number | undefined>(undefined);
  const [src, setSrc] = useState<string | null>(null);
  const [linkState, setLinkState] = useState<PreviewState | null>(null);
  const [frameState, setFrameState] = useState<PreviewState>("ok");
  const [loaded, setLoaded] = useState(false);
  const [slow, setSlow] = useState(false);
  const [width, setWidth] = useState<PreviewWidth>(rememberedWidth);
  /** Bumped for a new link: reload, an expired one, a retry. */
  const [linkTry, setLinkTry] = useState(0);
  /** Bumped to ask for the port list now. */
  const [poke, setPoke] = useState(0);
  /** New links asked for after "expired" in the current minute (at most 5). */
  const expiredTries = useRef({ n: 0, since: 0 });

  // The port list, polled: quickly (with backoff) while there is nothing to
  // show, slowly while the site shows.
  useEffect(() => {
    let stop = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let attempt = 0;
    const load = () => {
      api
        .preview(session.id)
        .then((i) => {
          if (stop) return;
          setInfo(i);
          if (i.state === "ok") attempt = 0;
          const again = i.state === "ok" ? REFRESH_MS : previewMessage(i.state).retry ? backoff(attempt++) : 0;
          if (again) timer = setTimeout(load, again);
        })
        .catch((e: unknown) => {
          if (stop) return;
          if (e instanceof ApiError && e.status === 404) return; // the session is gone
          setInfo({ state: "lost", ports: [] });
          timer = setTimeout(load, backoff(attempt++));
        });
    };
    load();
    return () => {
      stop = true;
      clearTimeout(timer);
    };
  }, [session.id, session.status, poke]);

  // Which port: the one chosen before while it still listens. A port that
  // vanishes is kept (a dev server restarting) and shown as closed.
  useEffect(() => {
    if (info?.state !== "ok" || port !== undefined) return;
    setPort(choosePort(info.ports, rememberedPort(session.id)));
  }, [info, port, session.id]);

  // A fresh one-minute link for the frame.
  useEffect(() => {
    if (port === undefined) return;
    let stop = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    api
      .openPreview(session.id, port)
      .then(({ url }) => {
        if (stop) return;
        setSrc(url);
        setLinkState(null);
        setFrameState("ok");
        setLoaded(false);
        setSlow(false);
      })
      .catch((e: unknown) => {
        if (stop) return;
        const st = (e instanceof ApiError && stateOf(e.body)) || "lost";
        setLinkState(st);
        if (previewMessage(st).retry) timer = setTimeout(() => setLinkTry((n) => n + 1), backoff(Math.min(linkTry, 6)));
      });
    return () => {
      stop = true;
      clearTimeout(timer);
    };
  }, [session.id, port, linkTry]);

  // A page that takes too long gets a way out.
  useEffect(() => {
    if (!src || loaded) return;
    const t = setTimeout(() => setSlow(true), SLOW_MS);
    return () => clearTimeout(t);
  }, [src, loaded]);

  // States from Brine's own pages in the frame.
  useEffect(() => {
    const on = (e: MessageEvent) => {
      const m = readFrameMessage(e, src);
      if (!m) return;
      if (m.state === "expired") {
        const t = expiredTries.current;
        if (Date.now() - t.since > 60_000) Object.assign(t, { n: 0, since: Date.now() });
        if (t.n++ < 5) setTimeout(() => setLinkTry((n) => n + 1), backoff(t.n));
        else setTimeout(() => setLinkTry((n) => n + 1), Math.max(0, t.since + 60_000 - Date.now()));
        return;
      }
      // The site runs in the frame's origin and can post these too: only a
      // user action (reload, another port) resets the expired-link budget.
      setFrameState(m.state);
      if (m.state === "no-server" || m.state === "port-closed") setPoke((n) => n + 1);
    };
    window.addEventListener("message", on);
    return () => window.removeEventListener("message", on);
  }, [src]);

  const choose = (p: number) => {
    expiredTries.current = { n: 0, since: 0 };
    rememberPort(session.id, p);
    setPort(p);
  };
  const reload = () => {
    expiredTries.current = { n: 0, since: 0 };
    setSrc(null);
    setLinkTry((n) => n + 1);
  };
  const openTab = useCallback(() => {
    if (port === undefined) return;
    // Opened now, while the click still counts, then sent to the link.
    const w = window.open("", "_blank");
    api
      .openPreview(session.id, port)
      .then(({ url }) => {
        if (w) {
          w.opener = null;
          w.location.href = url;
        } else window.open(url, "_blank", "noopener");
      })
      .catch((e: Error) => {
        w?.close();
        onError(e.message);
      });
  }, [port, session.id, onError]);
  const setW = (w: PreviewWidth) => {
    rememberWidth(w);
    setWidth(w);
  };

  const ports = info?.ports ?? [];
  const portGone = info?.state === "ok" && port !== undefined && !ports.some((p) => p.port === port);
  const shown: PreviewState | null =
    info && info.state !== "ok"
      ? info.state
      : portGone
        ? "port-closed"
        : (linkState ?? (frameState !== "ok" ? frameState : null));
  const canOpen = port !== undefined && info?.state === "ok";
  const frameUp = canOpen && !portGone;

  // A link opens once: when the frame goes away (port closed, session
  // paused) and comes back, it needs a fresh one, or it would show "expired".
  const relink = useRef(false);
  useEffect(() => {
    if (!frameUp) {
      if (src) {
        relink.current = true;
        setSrc(null);
      }
      return;
    }
    if (relink.current) {
      relink.current = false;
      setLinkTry((n) => n + 1);
    }
  }, [frameUp, src]);

  return (
    <div className="flex min-h-0 flex-1 flex-col bg-[var(--term-bg)]" data-testid="preview">
      <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-[var(--line)] px-2 py-1.5">
        {ports.length > 1 || (portGone && ports.length > 0) ? (
          <select
            className="field sm"
            aria-label="Port"
            value={port ?? ""}
            onChange={(e) => choose(Number(e.target.value))}
          >
            {portGone && port !== undefined ? <option value={port}>{`:${port} (closed)`}</option> : null}
            {ports.map((p) => (
              <option key={p.port} value={p.port}>
                {p.process ? `:${p.port} · ${p.process}` : `:${p.port}`}
              </option>
            ))}
          </select>
        ) : port !== undefined ? (
          <span
            className="font-mono text-[11.5px] text-[var(--t2)]"
            title="The port the site listens on in the session"
          >
            :{port}
            {ports[0]?.process ? <span className="text-[var(--t4)]"> · {ports[0].process}</span> : null}
          </span>
        ) : null}
        <span className="flex-1" />
        <div className="seg" role="group" aria-label="Width">
          <button type="button" aria-pressed={width === "phone"} title="Phone width" onClick={() => setW("phone")}>
            <Icon name="phone" size={14} />
          </button>
          <button
            type="button"
            aria-pressed={width === "desktop"}
            title="Desktop width"
            onClick={() => setW("desktop")}
          >
            <Icon name="monitor" size={14} />
          </button>
        </div>
        <button
          type="button"
          className="icon-btn"
          aria-label="Reload"
          title="Reload"
          disabled={!canOpen}
          onClick={reload}
        >
          <Icon name="refresh" size={15} />
        </button>
        <button
          type="button"
          className="icon-btn"
          aria-label="Open in a new tab"
          title="Open in a new tab"
          disabled={!canOpen}
          onClick={openTab}
        >
          <Icon name="ext" size={15} />
        </button>
      </div>
      <div className="relative flex min-h-0 flex-1 justify-center overflow-auto">
        {src && frameUp ? (
          <iframe
            key={src}
            src={src}
            title={`Preview of ${session.name}`}
            sandbox={FRAME_SANDBOX}
            referrerPolicy="no-referrer"
            allow="clipboard-write"
            onLoad={() => setLoaded(true)}
            className="h-full border-0 bg-white"
            style={width === "phone" ? { width: PHONE_WIDTH, maxWidth: "100%" } : { width: "100%" }}
          />
        ) : null}
        {shown ? (
          <Notice
            state={shown}
            port={port}
            onOpenTab={shown === "frame-refused" ? openTab : undefined}
            onReload={previewMessage(shown).retry ? undefined : canOpen ? reload : undefined}
          />
        ) : !src || !canOpen ? (
          <Notice state={null} text="Looking for the session's web server…" />
        ) : !loaded ? (
          <Notice
            state={null}
            text={slow ? "The site is taking long to load." : "Loading the preview…"}
            onReload={slow ? reload : undefined}
            faint={!slow}
          />
        ) : null}
      </div>
    </div>
  );
}

/** A message over the frame: what happened and what to do. */
function Notice({
  state,
  text,
  port,
  onOpenTab,
  onReload,
  faint,
}: {
  state: PreviewState | null;
  text?: string;
  port?: number;
  onOpenTab?: () => void;
  onReload?: () => void;
  faint?: boolean;
}) {
  const m = state ? previewMessage(state, port) : null;
  return (
    <div
      role="status"
      data-state={state ?? "loading"}
      className={
        "absolute inset-0 flex flex-col items-center justify-center gap-3 p-6 text-center " +
        (faint ? "pointer-events-none bg-transparent" : "bg-[var(--term-bg)]")
      }
    >
      <p className="max-w-md text-[13px] text-[var(--t2)]">{m ? m.text : text}</p>
      {m?.retry ? <span className="live-dot" aria-hidden /> : null}
      <div className="flex gap-2">
        {onOpenTab ? (
          <button type="button" className="btn primary sm" onClick={onOpenTab}>
            <Icon name="ext" size={14} /> Open in a new tab
          </button>
        ) : null}
        {onReload ? (
          <button type="button" className="btn sm" onClick={onReload}>
            <Icon name="refresh" size={14} /> Reload
          </button>
        ) : null}
      </div>
    </div>
  );
}

/** Keeps a failure in the preview from taking the session page (and its terminal) down. */
export class PreviewBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  override state = { failed: false };
  static getDerivedStateFromError() {
    return { failed: true };
  }
  override render() {
    if (!this.state.failed) return this.props.children;
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-3 bg-[var(--term-bg)] p-6 text-center">
        <p className="text-[13px] text-[var(--t2)]">The preview stopped working. The terminal is not affected.</p>
        <button type="button" className="btn sm" onClick={() => this.setState({ failed: false })}>
          <Icon name="refresh" size={14} /> Try again
        </button>
      </div>
    );
  }
}
