import { useEffect, useState } from "react";
import { BrineCube } from "../components/cli-cube";
import { Icon } from "../components/icons";

/** What /oauth/status answers to the browser that opened a sign-in. */
export interface SignIn {
  name: string;
  number: number;
  state: "pending" | "approved" | "denied";
  expires_at: string;
}

type View = { kind: "loading" } | { kind: "gone" } | { kind: "error"; text: string } | { kind: "ok"; s: SignIn };

/** How long is left, as m:ss. */
export function timeLeft(expires: string, now = Date.now()): string {
  const s = Math.max(0, Math.round((Date.parse(expires) - now) / 1000));
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`;
}

/** Where the browser goes once a device answered: back to the CLI. */
export function continueURL(id: string): string {
  return `/oauth/continue?r=${encodeURIComponent(id)}`;
}

/**
 * /connect?r=ID: a CLI on another computer opened this page to sign in to
 * Brine. It shows the number to pick on a paired device, then sends the
 * browser back to the CLI. Only this browser (its cookie) can see the
 * number or finish the sign-in.
 */
export function ConnectPage() {
  const id = new URLSearchParams(location.search).get("r") ?? "";
  const [view, setView] = useState<View>({ kind: "loading" });
  const [, tick] = useState(0);

  useEffect(() => {
    if (!id) {
      setView({ kind: "gone" });
      return;
    }
    let stop = false;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const res = await fetch(`/oauth/status?r=${encodeURIComponent(id)}`, { credentials: "same-origin" });
        if (stop) return;
        if (res.status === 404) {
          setView({ kind: "gone" });
          return;
        }
        if (!res.ok) {
          const j = (await res.json().catch(() => ({}))) as { error_description?: string };
          setView({ kind: "error", text: j.error_description ?? `HTTP ${res.status}` });
          return;
        }
        const s = (await res.json()) as SignIn;
        setView({ kind: "ok", s });
        if (s.state !== "pending") {
          // Approved or denied: the CLI learns which on its own page.
          timer = setTimeout(() => location.assign(continueURL(id)), s.state === "approved" ? 600 : 1500);
          return;
        }
      } catch {
        if (stop) return;
      }
      timer = setTimeout(() => void poll(), 1500);
    };
    void poll();
    const t = setInterval(() => tick((n) => n + 1), 1000);
    return () => {
      stop = true;
      clearTimeout(timer);
      clearInterval(t);
    };
  }, [id]);

  return (
    <div className="tank flex min-h-full flex-col items-center justify-center px-4 py-10">
      <div className="brand mb-6 flex items-center gap-2.5">
        <BrineCube size={28} />
        <span className="wm">
          saltbe <span>brine</span>
        </span>
      </div>
      <section className="glass view-in w-full max-w-[440px] p-6 text-center sm:p-7" aria-live="polite">
        {view.kind === "loading" ? <p className="sub">Loading…</p> : null}
        {view.kind === "gone" ? (
          <>
            <h1 className="text-[22px] font-normal tracking-tight text-[var(--t1)]">This sign-in is over</h1>
            <p className="sub mt-2 text-[13.5px] leading-relaxed">
              It expired, was already used, or was opened in another browser. Start it again from the CLI.
            </p>
          </>
        ) : null}
        {view.kind === "error" ? (
          <>
            <h1 className="text-[22px] font-normal tracking-tight text-[var(--t1)]">Can't connect</h1>
            <p className="sub c-red mt-2 text-[13.5px] leading-relaxed">{view.text}</p>
          </>
        ) : null}
        {view.kind === "ok" ? <Waiting s={view.s} /> : null}
      </section>
    </div>
  );
}

function Waiting({ s }: { s: SignIn }) {
  if (s.state === "approved")
    return (
      <>
        <Icon name="check" size={28} className="c-green mx-auto" />
        <h1 className="mt-3 text-[22px] font-normal tracking-tight text-[var(--t1)]">Approved</h1>
        <p className="sub mt-2 text-[13.5px]">Going back to {s.name}…</p>
      </>
    );
  if (s.state === "denied")
    return (
      <>
        <h1 className="text-[22px] font-normal tracking-tight text-[var(--t1)]">Denied</h1>
        <p className="sub mt-2 text-[13.5px] leading-relaxed">
          A different number was chosen, or the request was denied. Start again from the CLI if it was yours.
        </p>
      </>
    );
  return (
    <>
      <p className="sub text-[13.5px]">
        <b className="font-medium text-[var(--t1)]">{s.name}</b> on this computer asks to control Brine.
      </p>
      <p
        className="mt-5 font-mono text-[64px] leading-none font-semibold tracking-tight text-[var(--t1)]"
        aria-label="Number"
      >
        {s.number}
      </p>
      <p className="sub mt-5 text-[13.5px] leading-relaxed">
        On your phone or another device paired with full access, choose this number. Or run{" "}
        <span className="code">brine mcp approve</span> on the computer running Brine.
      </p>
      <p className="t4 mt-4 text-[12px]">{`Expires in ${timeLeft(s.expires_at)}`}</p>
    </>
  );
}
