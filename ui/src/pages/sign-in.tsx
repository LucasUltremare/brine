import { cn } from "../brand";
import { useEffect, useRef, useState, type FormEvent } from "react";
import { api } from "../lib/api";
import { navigate } from "../lib/router";
import { BrineCube } from "../components/cli-cube";
import { Icon } from "../components/icons";

/** /auth#t=TOKEN: exchange the owner link for a cookie, then go home. */
export function AuthPage({ onSignedIn }: { onSignedIn: () => void }) {
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    const token = new URLSearchParams(location.hash.slice(1)).get("t");
    history.replaceState(null, "", "/auth"); // drop the token from the address bar and history
    if (!token) {
      setError("This link has no token.");
      return;
    }
    api
      .signIn(token)
      .then(() => {
        onSignedIn();
        navigate("/", true);
      })
      .catch((e: Error) => setError(e.message));
  }, [onSignedIn]);
  return error ? <PairPage note={error} onSignedIn={onSignedIn} /> : <Splash />;
}

export function Splash() {
  return (
    <div className="tank flex h-full items-center justify-center">
      <BrineCube size={56} className="forming" />
    </div>
  );
}

const isLocalHost = () => ["localhost", "127.0.0.1", "[::1]"].includes(location.hostname);

/** A readable default name for this device, from the browser. */
export function guessDeviceName(ua = navigator.userAgent): string {
  const os = /iPhone/.test(ua)
    ? "iPhone"
    : /iPad/.test(ua)
      ? "iPad"
      : /Android/.test(ua)
        ? "Android phone"
        : /Mac OS X/.test(ua)
          ? "Mac"
          : /Windows/.test(ua)
            ? "Windows PC"
            : /Linux/.test(ua)
              ? "Linux"
              : "Device";
  const browser = /Edg\//.test(ua)
    ? "Edge"
    : /Firefox\//.test(ua)
      ? "Firefox"
      : /Chrome\//.test(ua)
        ? "Chrome"
        : /Safari\//.test(ua)
          ? "Safari"
          : "";
  return browser ? `${os} · ${browser}` : os;
}

/** Normalizes what the user typed into the 8 code characters. */
export function cleanCode(v: string): string {
  return v
    .toUpperCase()
    .replace(/[^A-Z0-9]/g, "")
    .slice(0, 8);
}

/** The salt cube with the family's fixed face colours (the only iconography on this screen). */
function SaltCube({ size }: { size: number }) {
  return (
    <svg viewBox="0 0 100 100" width={size} height={size} className="shrink-0" aria-hidden="true">
      <g stroke="rgba(5,13,27,0.25)" strokeWidth={1.5} strokeLinejoin="round">
        <polygon points="50,7 87,28.5 50,50 13,28.5" fill="#f4fafd" />
        <polygon points="13,28.5 50,50 50,93 13,71.5" fill="#dceffa" />
        <polygon points="87,28.5 87,71.5 50,93 50,50" fill="#94a7b6" />
      </g>
    </svg>
  );
}

const inlineCode = cn("rounded border border-navy-700 bg-navy-900 px-1.5 py-0.5 font-mono text-[0.9em] text-ice-100");

/** /pair (and the signed-out screen): type or scan a one-time code to pair this device. */
export function PairPage({ note, onSignedIn }: { note?: string; onSignedIn: () => void }) {
  const [code, setCode] = useState("");
  const [name, setName] = useState(() => guessDeviceName());
  const [error, setError] = useState<string | null>(note ?? null);
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);

  useEffect(() => {
    const c = new URLSearchParams(location.hash.slice(1)).get("c");
    if (c) {
      setCode(cleanCode(c));
      history.replaceState(null, "", "/pair"); // the code is single use; keep it out of history
    }
    input.current?.focus();
  }, []);

  const submit = (e?: FormEvent) => {
    e?.preventDefault();
    if (code.length !== 8) return;
    setBusy(true);
    setError(null);
    api
      .pair(code, name.trim())
      .then(() => {
        onSignedIn();
        navigate("/", true);
      })
      .catch((err: Error) => setError(err.message))
      .finally(() => setBusy(false));
  };

  const standalone = matchMedia("(display-mode: standalone)").matches;
  const ios = /iPhone|iPad/.test(navigator.userAgent);

  // Saltbe sign-in look: always navy, whatever theme this device uses elsewhere.
  return (
    <div className="scheme-dark flex min-h-full flex-col bg-navy-950 font-sans text-base text-ice-100 antialiased selection:bg-accent-500 selection:text-navy-950">
      <header className="border-b border-navy-800/80 pt-[env(safe-area-inset-top)]">
        <div className="mx-auto flex h-20 max-w-6xl items-center justify-between gap-6 px-6">
          <div className="flex items-center gap-2">
            <SaltCube size={28} />
            <span className="text-lg font-semibold tracking-tight text-ice-50">brine</span>
          </div>
        </div>
      </header>

      <main className="mx-auto flex w-full max-w-md flex-1 flex-col px-6 py-20">
        <div className="flex flex-col items-center text-center">
          <SaltCube size={64} />
          <h1 className="mt-8 text-3xl font-semibold tracking-tight text-ice-50">Pair this device</h1>
          <p className="mt-3 text-ice-300">
            Type the 8-character code from <b className="font-medium text-ice-100">Settings → Devices</b>, or run{" "}
            <span className={inlineCode}>brine pair</span> on the computer where Brine runs.
          </p>
        </div>

        <section className="mt-10 rounded-card border border-navy-700 bg-navy-900/70 p-6 shadow-lg shadow-navy-950/40">
          <form onSubmit={submit} className="flex flex-col gap-4">
            <div className="flex flex-col gap-3">
              <span className="text-xs font-semibold tracking-widest text-navy-300 uppercase" aria-hidden>
                Pairing code
              </span>
              <label className="group relative block" aria-label="Pairing code">
                <input
                  ref={input}
                  value={code}
                  onChange={(e) => setCode(cleanCode(e.target.value))}
                  inputMode="text"
                  autoCapitalize="characters"
                  autoComplete="one-time-code"
                  autoCorrect="off"
                  spellCheck={false}
                  maxLength={9}
                  className="absolute inset-0 z-10 opacity-0"
                  aria-invalid={error ? true : undefined}
                  aria-describedby="pair-error"
                />
                <span className="flex justify-between gap-1.5" aria-hidden>
                  {Array.from({ length: 8 }, (_, i) => (
                    <span key={i} className="contents">
                      {i === 4 ? <span className="w-2 self-center border-t border-navy-600" /> : null}
                      <span
                        className={cn(
                          "flex h-12 min-w-0 flex-1 items-center justify-center rounded-lg border border-navy-600 bg-navy-950/60 font-mono text-lg font-semibold text-ice-50 transition-colors",
                          i === Math.min(code.length, 7) &&
                            "group-focus-within:border-accent-400 group-focus-within:ring-2 group-focus-within:ring-accent-500/30",
                        )}
                      >
                        {code[i] ?? ""}
                      </span>
                    </span>
                  ))}
                </span>
              </label>
            </div>

            <label className="flex flex-col gap-1.5">
              <span className="text-sm font-medium text-ice-100">Name this device</span>
              <input
                className="h-11 rounded-lg border border-navy-600 bg-navy-950/60 px-3.5 text-sm text-ice-50 transition-colors placeholder:text-navy-300 focus:border-accent-400 focus:ring-2 focus:ring-accent-500/30 focus:outline-none"
                value={name}
                onChange={(e) => setName(e.target.value)}
                maxLength={60}
              />
            </label>

            <button
              type="submit"
              className="inline-flex h-12 w-full items-center justify-center gap-2 rounded-lg bg-accent-500 px-6 text-base font-semibold text-navy-950 transition-colors hover:bg-accent-400 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent-400 disabled:pointer-events-none disabled:opacity-50"
              disabled={code.length !== 8 || busy}
            >
              {busy ? "Pairing…" : "Pair"}
            </button>

            <p id="pair-error" className="text-sm text-danger empty:hidden" role="alert">
              {error ?? ""}
            </p>
          </form>
        </section>

        {isLocalHost() ? (
          <p className="mt-6 text-center text-xs leading-relaxed text-navy-300">
            On the computer running Brine? Run <span className={inlineCode}>brine ui --open</span> (or just{" "}
            <span className={inlineCode}>brine</span>) to sign in without a code.
          </p>
        ) : null}
        {ios && !standalone ? (
          <ol className="mt-6 flex list-decimal flex-col gap-1.5 pl-5 text-xs leading-relaxed text-navy-300">
            <li>
              <span>Pair with the code above. It works once and expires 10 minutes after it is shown.</span>
            </li>
            <li>
              <span>
                Then add Brine to your Home Screen: Share <Icon name="ext" size={12} className="inline" /> → Add to Home
                Screen.
              </span>
            </li>
          </ol>
        ) : null}
      </main>

      <footer className="border-t border-navy-800/80 bg-navy-950 pb-[env(safe-area-inset-bottom)]">
        <div className="mx-auto flex h-14 max-w-6xl items-center gap-2 px-6 text-xs text-navy-300">
          <SaltCube size={14} />
          <span>brine</span>
        </div>
      </footer>
    </div>
  );
}
