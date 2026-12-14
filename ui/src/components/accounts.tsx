import { locale } from "../lib/i18n";
import { modelLabel } from "../lib/models";
import { Cube } from "../brand";
import { lazy, Suspense, useEffect, useState, type FormEvent, type ReactNode } from "react";
import { useAccounts } from "../lib/accounts";
import { api, type Account, type AccountID, type AccountMethod, type GitHubRepo } from "../lib/api";
import { CLI_COLOR } from "./cli-cube";
import { ConfirmSheet, NewSessionSheet } from "./dialogs";
import { GitHubReposSheet } from "./github-repos";
import { Icon } from "./icons";
import { Sheet } from "./sheet";

const SignInTerminal = lazy(() => import("./sign-in-terminal"));

const ABOUT: Record<AccountID, string> = {
  claude: "Your Claude subscription (Pro, Max, Team or Enterprise) through a token, or an Anthropic API key.",
  codex: "Sign in with ChatGPT, or use an OpenAI API key.",
  gemini: "A Gemini API key from Google AI Studio.",
  antigravity: "Google's Antigravity CLI: sign in with Google in the terminal, or use a Gemini API key.",
  github:
    "Lets Brine list and clone your repositories and publish your session branches. Sessions never get this sign-in.",
};

const METHOD_LABEL: Record<AccountMethod, string> = {
  token: "Subscription token",
  api_key: "API key",
  device: "Signed in",
};

function AccountMark({ id, size = 30 }: { id: AccountID; size?: number }) {
  if (id === "github")
    return (
      <span
        className="grid shrink-0 place-items-center rounded-[10px] border border-[var(--line)] bg-[var(--raised)]"
        style={{ width: size, height: size }}
      >
        <Icon name="branch" size={Math.round(size * 0.55)} />
      </span>
    );
  return <Cube color={CLI_COLOR[id]} size={size} />;
}

function since(iso?: string): string {
  if (!iso) return "";
  return new Date(iso).toLocaleDateString(locale, { month: "short", day: "numeric", year: "numeric" });
}

/** The account cards (Settings → Accounts and the first-run guide). */
export function AccountsPanel({ onError, compact }: { onError: (m: string) => void; compact?: boolean }) {
  const list = useAccounts(onError);
  const [open, setOpen] = useState<Account | null>(null);
  const [drop, setDrop] = useState<Account | null>(null);
  const [repos, setRepos] = useState(false);
  const [startOn, setStartOn] = useState<GitHubRepo | null>(null);
  if (!list) return <div className="card h-40 animate-pulse" aria-busy="true" />;
  const current = (a: Account | null) => (a ? (list.find((x) => x.id === a.id) ?? a) : null);
  return (
    <>
      <section className="card divide">
        {list.map((a) => (
          <div key={a.id} className="srow">
            <AccountMark id={a.id} size={compact ? 26 : 30} />
            <div className="min-w-0 flex-1">
              <p className="h3 flex items-center gap-2 text-[13.5px] whitespace-nowrap">
                {a.name}
                {a.connected ? (
                  <span className="chip working sm">
                    <i className="dot" />
                    Connected
                  </span>
                ) : null}
              </p>
              <div className="sub mt-0.5">
                {a.connected ? (
                  <span className="mono text-[11.5px]">
                    {METHOD_LABEL[a.method ?? "device"]}
                    {a.id === "codex" && a.method === "device" ? " with ChatGPT" : ""}
                    {a.fingerprint ? ` · ${a.fingerprint}` : ""}
                    {a.connected_at ? <span className="hidden sm:inline"> · since {since(a.connected_at)}</span> : null}
                  </span>
                ) : compact ? null : (
                  ABOUT[a.id]
                )}
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-1.5">
              {a.connected && a.models?.length ? (
                <label className="flex items-center">
                  <span className="sr-only">Model for new {a.name} sessions</span>
                  <select
                    className="field h-8 w-auto text-[12.5px]"
                    title="Model for new sessions"
                    value={a.model || "default"}
                    onChange={(e) =>
                      void api.setAccountModel(a.id, e.target.value).catch((err: Error) => onError(err.message))
                    }
                  >
                    {a.models.map((m) => (
                      <option key={m} value={m}>
                        {modelLabel(m)}
                      </option>
                    ))}
                  </select>
                </label>
              ) : null}
              {a.connected ? (
                <>
                  {a.id === "github" ? (
                    <button type="button" className="btn sm" onClick={() => setRepos(true)}>
                      Repositories
                    </button>
                  ) : null}
                  <button type="button" className="btn sm" onClick={() => setOpen(a)}>
                    Change
                  </button>
                  <button
                    type="button"
                    className="icon-btn hidden sm:inline-flex"
                    aria-label={`Disconnect ${a.name}`}
                    onClick={() => setDrop(a)}
                  >
                    <Icon name="x" size={15} />
                  </button>
                </>
              ) : (
                <button type="button" className="btn primary sm" onClick={() => setOpen(a)}>
                  Connect
                </button>
              )}
            </div>
          </div>
        ))}
      </section>
      {open ? (
        <ConnectSheet
          account={current(open)!}
          onClose={() => setOpen(null)}
          onDisconnect={() => {
            setDrop(open);
            setOpen(null);
          }}
        />
      ) : null}
      {repos ? (
        <GitHubReposSheet
          onClose={() => setRepos(false)}
          onStart={(r) => {
            setRepos(false);
            setStartOn(r);
          }}
        />
      ) : null}
      {startOn ? <NewSessionSheet initialRepo={startOn} onClose={() => setStartOn(null)} onError={onError} /> : null}
      {drop ? (
        <ConfirmSheet
          title={`Disconnect ${drop.name}?`}
          body={
            drop.id === "github"
              ? "Brine forgets the GitHub sign-in. You can sign in again any time."
              : "Brine deletes the saved sign-in. Running sessions keep working until they restart; new ones will ask you to sign in inside the CLI."
          }
          action="Disconnect"
          danger
          onConfirm={() => void api.disconnectAccount(drop.id).catch((e: Error) => onError(e.message))}
          onClose={() => setDrop(null)}
        />
      ) : null}
    </>
  );
}

function Steps({ children }: { children: ReactNode[] }) {
  return (
    <ol className="steps">
      {children.map((c, i) => (
        <li key={i}>
          <span>{c}</span>
        </li>
      ))}
    </ol>
  );
}

/** Connect one account: run the official sign-in, paste a token, or paste an API key. */
function ConnectSheet({
  account,
  onClose,
  onDisconnect,
}: {
  account: Account;
  onClose: () => void;
  onDisconnect: () => void;
}) {
  const first: AccountMethod = account.method ?? account.methods[0] ?? "api_key";
  const [method, setMethod] = useState<AccountMethod>(first);
  const [running, setRunning] = useState(false);
  const [secret, setSecret] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState(false);
  const [wasConnected] = useState(account.connected && account.method === "device");
  // Brine saves the token `claude setup-token` prints by itself: a new one
  // shows as a new fingerprint (or connection time) in the account event.
  const [before] = useState(() => `${account.fingerprint ?? ""}|${account.connected_at ?? ""}`);

  // A device sign-in finishes inside the terminal; the account event tells us.
  useEffect(() => {
    if (method === "device" && account.connected && account.method === "device" && !wasConnected) setDone(true);
    if (
      method === "token" &&
      account.connected &&
      account.method === "token" &&
      `${account.fingerprint ?? ""}|${account.connected_at ?? ""}` !== before
    )
      setDone(true);
  }, [account, method, wasConnected, before]);

  const save = (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    api
      .connectAccount(account.id, method, secret)
      .then(() => {
        setSecret("");
        onClose();
      })
      .catch((err: Error) => setError(err.message))
      .finally(() => setBusy(false));
  };

  const terminal = running ? (
    <Suspense fallback={<div className="h-[300px] rounded-[var(--r-md)] bg-[var(--term-bg)]" />}>
      <SignInTerminal
        account={account.id}
        onEnd={() => setRunning(false)}
        codeField={account.id === "claude" && method === "token" ? "Paste the code here" : undefined}
      />
    </Suspense>
  ) : null;

  const startButton = (label: string) =>
    running ? null : (
      <button type="button" className="btn wide" onClick={() => setRunning(true)}>
        <Icon name="term" size={15} /> {label}
      </button>
    );

  const secretForm = (label: string, placeholder: string, hint: ReactNode) => (
    <form onSubmit={save} className="space-y-3">
      <label className="block">
        <span className="label mb-2 block">{label}</span>
        <input
          className="field mono"
          type="password"
          value={secret}
          onChange={(e) => setSecret(e.target.value)}
          placeholder={placeholder}
          autoComplete="off"
          autoCapitalize="none"
          spellCheck={false}
        />
        <span className="sub mt-1.5 block">{hint}</span>
      </label>
      {error ? <p className="sub c-red">{error}</p> : null}
      <button type="submit" className="btn primary lg wide" disabled={busy || secret.trim().length < 16}>
        {busy ? "Saving…" : "Save"}
      </button>
    </form>
  );

  const kept = "Stored encrypted on this computer and given only to the CLI inside your sessions. Never shown again.";

  return (
    <Sheet title={`Connect ${account.name}`} onClose={onClose} wide>
      <div className="space-y-4">
        {account.methods.length > 1 ? (
          <div className="seg wide" role="group" aria-label="How to connect">
            {account.methods.map((m) => (
              <button
                key={m}
                type="button"
                aria-pressed={method === m}
                onClick={() => {
                  setMethod(m);
                  setError(null);
                  setRunning(false);
                }}
              >
                {m === "api_key"
                  ? "API key"
                  : account.id === "codex"
                    ? "ChatGPT"
                    : account.id === "antigravity"
                      ? "Google"
                      : "Subscription"}
              </button>
            ))}
          </div>
        ) : null}

        {account.id === "claude" && method === "token" ? (
          done ? (
            <div className="space-y-4">
              <div className="note">
                <Icon name="check" size={15} />
                <span>{account.name} is connected.</span>
              </div>
              <button type="button" className="btn primary lg wide" onClick={onClose}>
                Done
              </button>
            </div>
          ) : (
            <>
              <Steps>
                {[
                  <>
                    Start the sign-in. It runs the official <span className="code">claude setup-token</span> in a
                    throwaway container.
                  </>,
                  <>Open the sign-in page and approve.</>,
                  <>Paste the code the page gives you below. Brine saves the token by itself.</>,
                ]}
              </Steps>
              {startButton("Start sign-in")}
              {terminal}
              <details className="sub">
                <summary className="cursor-pointer">Paste a token yourself</summary>
                <div className="mt-3">{secretForm("Token", "sk-ant-oat01-…", kept)}</div>
              </details>
            </>
          )
        ) : null}

        {method === "api_key" ? (
          <>
            <p className="sub">
              {account.id === "claude"
                ? "Create a key in the Anthropic Console. Usage is billed by Anthropic, not your subscription."
                : account.id === "codex"
                  ? "Create a key in the OpenAI platform. Usage is billed per request."
                  : "Create a key in Google AI Studio. Usage is billed per request."}
            </p>
            {secretForm("API key", account.id === "gemini" || account.id === "antigravity" ? "AIza…" : "sk-…", kept)}
          </>
        ) : null}

        {method === "device" ? (
          done ? (
            <div className="space-y-4">
              <div className="note">
                <Icon name="check" size={15} />
                <span>{account.name} is connected.</span>
              </div>
              <button type="button" className="btn primary lg wide" onClick={onClose}>
                Done
              </button>
            </div>
          ) : (
            <>
              {account.id === "codex" ? (
                <div className="note">
                  <Icon name="info" size={15} />
                  <span>
                    Turn on device code sign-in once in your ChatGPT security settings. OpenAI documents ChatGPT sign-in
                    for automation as an advanced use; an API key is the documented route.
                  </span>
                </div>
              ) : null}
              {account.id === "antigravity" ? (
                <div className="note">
                  <Icon name="info" size={15} />
                  <span>
                    Google&rsquo;s terms limit using a personal Google sign-in through other software. Brine only runs
                    the official CLI, where you sign in yourself, but an API key is the route Google documents.
                  </span>
                </div>
              ) : null}
              <Steps>
                {account.id === "codex"
                  ? [
                      <>
                        Start the sign-in. It runs the official <span className="code">codex login --device-auth</span>.
                      </>,
                      <>Open the link it shows, on any device, and type the one-time code.</>,
                      <>Approve. This window updates by itself.</>,
                    ]
                  : account.id === "antigravity"
                    ? [
                        <>
                          Start the sign-in. It runs the official <span className="code">agy login --no-browser</span>.
                        </>,
                        <>
                          Open the link it shows, sign in with Google, and paste the code it gives you into the
                          terminal.
                        </>,
                        <>This window updates by itself once the CLI says you are signed in.</>,
                      ]
                    : [
                        <>
                          Start the sign-in. It runs the official <span className="code">gh auth login</span>.
                        </>,
                        <>Open github.com/login/device, on any device, and type the one-time code it shows.</>,
                        <>Approve. This window updates by itself.</>,
                      ]}
              </Steps>
              {startButton("Start sign-in")}
              {terminal}
              <p className="sub">The sign-in is kept in a folder on this computer that Brine mounts but never opens.</p>
            </>
          )
        ) : null}
        {account.connected ? (
          <button type="button" className="btn ghost danger wide sm:hidden" onClick={onDisconnect}>
            Disconnect {account.name}
          </button>
        ) : null}
      </div>
    </Sheet>
  );
}
