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

  return (
    <div className="tank flex min-h-full flex-col items-center justify-center px-4 py-10">
      <div className="brand mb-6 flex items-center gap-2.5">
        <BrineCube size={28} />
        <span className="wm">
          saltbe <span>brine</span>
        </span>
      </div>
      <section className="glass view-in w-full max-w-[440px] p-6 sm:p-7">
        <h1 className="text-[24px] font-normal tracking-tight text-[var(--t1)]">Pair this device</h1>
        <p className="sub mt-2 text-[13.5px] leading-relaxed">
          Type the 8-character code from <b className="font-medium text-[var(--t1)]">Settings → Devices</b>, or run{" "}
          <span className="code">brine pair</span> on the computer where Brine runs.
        </p>
        <form onSubmit={submit} className="mt-5">
          <label className="relative block" aria-label="Pairing code">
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
              aria-describedby="pair-error"
            />
            <span className="flex justify-between gap-1.5" aria-hidden>
              {Array.from({ length: 8 }, (_, i) => (
                <span key={i} className="contents">
                  {i === 4 ? <span className="w-2 self-center border-t-2 border-[var(--g-600)]" /> : null}
                  <span
                    className={cn(
                      "flex h-12 flex-1 items-center justify-center rounded-[10px] bg-[rgb(var(--ink)/0.06)] font-mono text-[19px] font-semibold text-[var(--t1)] shadow-[var(--edge)]",
                      i === code.length && "outline-2 outline-[rgb(var(--ink)/0.5)]",
                    )}
                  >
                    {code[i] ?? ""}
                  </span>
                </span>
              ))}
            </span>
          </label>
          <label className="mt-4 block">
            <span className="label mb-2 block">Name this device</span>
            <input className="field" value={name} onChange={(e) => setName(e.target.value)} maxLength={60} />
          </label>
          <p id="pair-error" className="sub c-red mt-3 min-h-5" role="alert">
            {error ?? ""}
          </p>
          <button type="submit" className="btn primary lg wide mt-1" disabled={code.length !== 8 || busy}>
            {busy ? "Pairing…" : "Pair"}
          </button>
        </form>
        {isLocalHost() ? (
          <p className="sub mt-5 border-t border-[var(--line)] pt-4 text-[12.5px]">
            On the computer running Brine? Run <span className="code">brine ui --open</span> (or just{" "}
            <span className="code">brine</span>) to sign in without a code.
          </p>
        ) : null}
        {ios && !standalone ? (
          <ol className="steps mt-5 border-t border-[var(--line)] pt-4">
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
      </section>
    </div>
  );
}
