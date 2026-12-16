import { Cube, cn } from "../brand";
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { useAccounts } from "../lib/accounts";
import { api, type GitHubRepo, type NetStatus } from "../lib/api";
import { useFeed } from "../lib/feed";
import { navigate } from "../lib/router";
import { AGENT_PROJECT, plural } from "../lib/sessions";
import { LanguagePicker } from "../components/language";
import { AccountsPanel } from "../components/accounts";
import { BRINE_CUBE, BrineCube, CLI_COLOR } from "../components/cli-cube";
import { GitHubRepoPicker } from "../components/github-repos";
import { Icon, type IconName } from "../components/icons";
import { NEW_SESSION_EVENT } from "../components/shell";

// First run: welcome, the accounts (GitHub too, so a project can come from
// it), a project, the phone, done.
const STEPS = ["Welcome", "Accounts", "Project", "Phone", "Done"] as const;

function Floating({
  x,
  y,
  size,
  rot,
  children,
  light,
}: {
  x: string;
  y: number;
  size: number;
  rot: number;
  children: ReactNode;
  light?: boolean;
}) {
  return (
    <span
      className={cn(
        "absolute flex items-center justify-center rounded-[28%] border shadow-[inset_0_1px_0_rgb(var(--ink)/0.16),0_18px_30px_-12px_rgb(0_0_0/0.8)]",
        light
          ? "border-white bg-[linear-gradient(160deg,#fafafa,#d8d8dc)]"
          : "border-[rgb(var(--ink)/0.1)] bg-[linear-gradient(160deg,#343437,#1e1e20)] text-[var(--t1)]",
      )}
      style={{ left: x, top: y, width: size, height: size, transform: `rotate(${rot}deg)` }}
    >
      {children}
    </span>
  );
}

function Hero({ step }: { step: number }) {
  const stars = [
    ["42%", 14, 0.8],
    ["24%", 150, 0.4],
    ["60%", 36, 0.5],
    ["92%", 78, 0.9],
    ["84%", 168, 0.5],
    ["8%", 120, 0.4],
    ["70%", 150, 0.6],
  ] as const;
  const tiles: ReactNode[] =
    step === 0
      ? [
          <Floating key="b" x="40%" y={44} size={88} rot={-4} light>
            <Cube color={BRINE_CUBE} size={54} />
          </Floating>,
          <Floating key="c" x="8%" y={36} size={56} rot={-12}>
            <Cube color={CLI_COLOR.claude} size={32} />
          </Floating>,
          <Floating key="x" x="24%" y={118} size={44} rot={8}>
            <Cube color={CLI_COLOR.codex} size={26} />
          </Floating>,
          <Floating key="g" x="68%" y={22} size={48} rot={10}>
            <Cube color={CLI_COLOR.gemini} size={28} />
          </Floating>,
          <Floating key="s" x="80%" y={96} size={58} rot={6}>
            <Cube color={CLI_COLOR.shell} size={34} />
          </Floating>,
        ]
      : step === 2
        ? [
            <Floating key="r" x="40%" y={40} size={84} rot={-6}>
              <Icon name="repo" size={34} />
            </Floating>,
            <Floating key="b" x="14%" y={90} size={52} rot={10}>
              <Icon name="branch" size={22} />
            </Floating>,
            <Floating key="f" x="72%" y={70} size={60} rot={-8}>
              <Icon name="folder" size={26} />
            </Floating>,
          ]
        : step === 1
          ? [
              <Floating key="k" x="42%" y={34} size={86} rot={-4} light>
                <span className="text-[#0f0f10]">
                  <Icon name="key" size={36} />
                </span>
              </Floating>,
              <Floating key="c" x="12%" y={56} size={54} rot={-10}>
                <Cube color={CLI_COLOR.claude} size={30} />
              </Floating>,
              <Floating key="x" x="74%" y={20} size={48} rot={10}>
                <Cube color={CLI_COLOR.codex} size={26} />
              </Floating>,
              <Floating key="g" x="78%" y={104} size={50} rot={-6}>
                <Cube color={CLI_COLOR.gemini} size={28} />
              </Floating>,
            ]
          : step === 3
            ? [
                <Floating key="p" x="42%" y={30} size={90} rot={-4} light>
                  <span className="text-[#0f0f10]">
                    <Icon name="phone" size={38} />
                  </span>
                </Floating>,
                <Floating key="t" x="12%" y={60} size={58} rot={-10}>
                  <Icon name="shield" size={24} />
                </Floating>,
                <Floating key="c" x="74%" y={84} size={54} rot={8}>
                  <Icon name="cloud" size={24} />
                </Floating>,
                <Floating key="w" x="70%" y={14} size={40} rot={12}>
                  <Icon name="wifi" size={18} />
                </Floating>,
              ]
            : [
                <Floating key="b" x="42%" y={40} size={88} rot={0} light>
                  <Cube color={BRINE_CUBE} size={54} />
                </Floating>,
                <Floating key="k" x="18%" y={80} size={48} rot={-8}>
                  <Icon name="check" size={22} />
                </Floating>,
                <Floating key="s" x="72%" y={60} size={52} rot={8}>
                  <Cube color={CLI_COLOR.claude} size={30} />
                </Floating>,
              ];
  return (
    <div className="horizon relative -mx-1.5 mt-2.5 mb-5 h-[196px]" aria-hidden>
      {stars.map(([x, y, o], i) => (
        <i key={i} className="absolute size-0.5 rounded-full bg-white" style={{ left: x, top: y, opacity: o }} />
      ))}
      {["2%", "58%", "76%", "96%"].map((x, i) => (
        <i
          key={x}
          className="absolute bottom-0 w-px bg-[linear-gradient(180deg,transparent,rgb(var(--ink)/0.1))]"
          style={{ left: x, height: [80, 120, 100, 60][i] }}
        />
      ))}
      {tiles}
    </div>
  );
}

export function WelcomePage({ onError }: { onError: (m: string) => void }) {
  const { projects } = useFeed();
  const [step, setStep] = useState(0);
  const [path, setPath] = useState("");
  const [busy, setBusy] = useState(false);
  const [net, setNet] = useState<NetStatus | null>(null);
  const [source, setSource] = useState<"folder" | "github">("folder");
  const [repo, setRepo] = useState<GitHubRepo | null>(null);
  const [paired, setPaired] = useState<number | null>(null);
  const accounts = useAccounts();
  const github = accounts?.find((a) => a.id === "github")?.connected ?? false;
  const own = projects.filter((p) => p.name !== AGENT_PROJECT);
  const ai = accounts?.filter((a) => a.id !== "github" && a.connected) ?? [];

  useEffect(() => {
    if (step === 3)
      api
        .network()
        .then(setNet)
        .catch(() => {});
    if (step === 4)
      api
        .devices()
        .then((d) => setPaired(d.devices.length))
        .catch(() => {});
  }, [step]);

  const finish = () => navigate("/", true);
  const addProject = (e: FormEvent) => {
    e.preventDefault();
    const add =
      source === "folder" && path.trim()
        ? api.addProject(path.trim())
        : source === "github" && repo && !repo.project
          ? api.cloneRepo(repo.full_name, repo.account)
          : null;
    if (!add) {
      setStep(3);
      return;
    }
    setBusy(true);
    add
      .then(() => {
        setPath("");
        setRepo(null);
        setStep(3);
      })
      .catch((err: Error) => onError(err.message))
      .finally(() => setBusy(false));
  };
  const setLAN = (v: boolean) =>
    api
      .setNetwork({ lan: v })
      .then(setNet)
      .catch((e: Error) => onError(e.message));
  const setTS = (v: boolean) =>
    api
      .setNetwork({ tailscale: v })
      .then(setNet)
      .catch((e: Error) => onError(e.message));

  const option = (icon: IconName, title: string, sub: string, on: boolean, onClick?: () => void) => (
    <button
      type="button"
      onClick={onClick}
      disabled={!onClick}
      aria-pressed={on}
      className={cn(
        "flex min-h-12 w-full items-center gap-3 rounded-[14px] px-3 py-2 text-left transition-colors",
        on
          ? "bg-[rgb(var(--ink)/0.09)] shadow-[var(--edge)]"
          : "bg-[rgb(var(--ink)/0.04)] hover:bg-[rgb(var(--ink)/0.06)]",
      )}
    >
      <Icon name={icon} size={18} className="text-[var(--t2)]" />
      <span className="min-w-0 flex-1">
        <span className="block text-[13.5px] font-medium text-[var(--t1)]">{title}</span>
        <span className="sub block text-[11.5px]">{sub}</span>
      </span>
      {on ? (
        <span className="chip working">
          <i className="dot" />
          On
        </span>
      ) : onClick ? (
        <span className="btn sm">Turn on</span>
      ) : null}
    </button>
  );

  const done = (ok: boolean, title: string, sub: string | undefined, fix: number) => (
    <li className="flex items-center gap-3 rounded-[14px] bg-[rgb(var(--ink)/0.05)] px-3 py-2.5">
      <span
        className={cn(
          "grid size-6 place-items-center rounded-full",
          ok ? "bg-[var(--green)] text-black" : "bg-[rgb(var(--ink)/0.08)]",
        )}
      >
        <Icon name={ok ? "check" : "info"} size={13} />
      </span>
      <span className="min-w-0 flex-1">
        <span className="block text-[13.5px] text-[var(--t1)]">{title}</span>
        {sub ? <span className="sub block text-[11.5px]">{sub}</span> : null}
      </span>
      {ok ? null : (
        <button type="button" className="btn sm" onClick={() => setStep(fix)}>
          Set up
        </button>
      )}
    </li>
  );

  let body: ReactNode;
  let cta: ReactNode;
  if (step === 0) {
    body = (
      <>
        <h1 className="text-[27px] leading-tight font-normal tracking-tight text-[var(--t1)]">Welcome to Brine</h1>
        <p className="mt-2 text-[15px] leading-relaxed text-[var(--t3)]">
          Every AI coding session runs in its own container on this computer. You reach them from the browser, your
          phone or the terminal.
        </p>
        <div className="mt-6">
          <LanguagePicker />
        </div>
      </>
    );
    cta = (
      <button type="button" className="cta" onClick={() => setStep(1)}>
        Get started <Icon name="chev-r" size={17} stroke={2.2} />
      </button>
    );
  } else if (step === 1) {
    body = (
      <>
        <h1 className="text-[27px] leading-tight font-normal tracking-tight text-[var(--t1)]">
          Connect your AI accounts
        </h1>
        <p className="mt-2 mb-4 text-[15px] leading-relaxed text-[var(--t3)]">
          Each CLI signs in with its own official tool. Brine keeps the result on this computer and hands it only to
          that CLI. Skip it and a CLI will ask you to sign in inside its session.
        </p>
        <AccountsPanel onError={onError} compact />
      </>
    );
    cta = (
      <button type="button" className="cta" onClick={() => setStep(2)}>
        Continue <Icon name="chev-r" size={17} stroke={2.2} />
      </button>
    );
  } else if (step === 2) {
    body = (
      <form id="project" onSubmit={addProject}>
        <h1 className="text-[27px] leading-tight font-normal tracking-tight text-[var(--t1)]">Add a project</h1>
        <p className="mt-2 text-[15px] leading-relaxed text-[var(--t3)]">
          A git repository. Each session gets its own copy and branch; your folder is never touched.
        </p>
        {own.length ? (
          <ul className="mt-4 space-y-1.5">
            {own.map((p) => (
              <li key={p.id} className="flex items-center gap-3 rounded-[14px] bg-[rgb(var(--ink)/0.06)] px-3 py-2.5">
                <Icon name="repo" size={16} />
                <span className="text-[13px] text-[var(--t1)]">{p.name}</span>
                <span className="sub trunc ml-auto font-mono text-[11px]">{p.host_path}</span>
              </li>
            ))}
          </ul>
        ) : null}
        <div className="seg mt-4" role="group" aria-label="Where the project is">
          <button type="button" aria-pressed={source === "folder"} onClick={() => setSource("folder")}>
            Folder on this computer
          </button>
          <button type="button" aria-pressed={source === "github"} onClick={() => setSource("github")}>
            GitHub
          </button>
        </div>
        {source === "folder" ? (
          <input
            className="field mono mt-3 h-11"
            value={path}
            onChange={(e) => setPath(e.target.value)}
            placeholder="/Users/you/code/my-app"
            aria-label="Project folder"
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
          />
        ) : github ? (
          <div className="mt-3">
            <GitHubRepoPicker selected={repo?.full_name} onSelect={setRepo} />
          </div>
        ) : (
          <p className="sub mt-3">
            Connect GitHub in the previous step to pick one of your repositories.{" "}
            <button type="button" className="link" onClick={() => setStep(1)}>
              Back to accounts
            </button>
          </p>
        )}
      </form>
    );
    cta = (
      <button
        type="submit"
        form="project"
        className="cta"
        disabled={busy || (source === "folder" ? !path.trim() && !own.length : !repo && !own.length)}
      >
        {busy && source === "github"
          ? `Cloning ${repo?.full_name ?? ""}…`
          : source === "folder" && path.trim()
            ? "Add project"
            : source === "github" && repo && !repo.project
              ? "Clone and add"
              : "Continue"}{" "}
        <Icon name="chev-r" size={17} stroke={2.2} />
      </button>
    );
  } else if (step === 3) {
    body = (
      <>
        <h1 className="text-[27px] leading-tight font-normal tracking-tight text-[var(--t1)]">
          Reach it from your phone
        </h1>
        <p className="mt-2 text-[15px] leading-relaxed text-[var(--t3)]">
          Brine is only on this computer until you choose. Nothing is exposed to the internet by default.
        </p>
        <div className="mt-4 space-y-1.5">
          {option("monitor", "This computer", "Always on", true)}
          {option(
            "wifi",
            "Local network",
            "Same Wi-Fi, plain HTTP",
            !!net?.lan.enabled,
            net && !net.lan.enabled ? () => void setLAN(true) : undefined,
          )}
          {option(
            "shield",
            "Tailscale",
            net?.tailscale.enabled ? `Anywhere, HTTPS · ${net.tailscale.state}` : "Anywhere, private HTTPS",
            !!net?.tailscale.enabled,
            net && !net.tailscale.enabled ? () => void setTS(true) : undefined,
          )}
          {option(
            "cloud",
            "Cloudflare Tunnel",
            "Your own domain · set up in Settings → Network",
            !!net?.cloudflare.enabled,
          )}
        </div>
      </>
    );
    cta = (
      <button type="button" className="cta" onClick={() => setStep(4)}>
        Continue <Icon name="chev-r" size={17} stroke={2.2} />
      </button>
    );
  } else {
    body = (
      <>
        <h1 className="text-[27px] leading-tight font-normal tracking-tight text-[var(--t1)]">You are set</h1>
        <ul className="mt-4 space-y-1.5">
          {done(
            ai.length > 0,
            ai.length ? `${ai.map((a) => a.name).join(", ")} connected` : "No AI account yet",
            ai.length ? undefined : "A CLI will ask you to sign in inside its session.",
            1,
          )}
          {done(own.length > 0, own.length ? `${plural(own.length, "project")} added` : "No project yet", undefined, 2)}
          {done(
            !!paired,
            paired ? `${plural(paired, "device")} paired` : "No phone yet",
            paired ? undefined : "Pair one any time: Settings → Devices.",
            3,
          )}
        </ul>
      </>
    );
    cta = (
      <>
        <button
          type="button"
          className="cta"
          onClick={() => {
            finish();
            // The sessions page opens New session on this event.
            setTimeout(() => window.dispatchEvent(new Event(NEW_SESSION_EVENT)), 300);
          }}
        >
          Start your first session <Icon name="chev-r" size={17} stroke={2.2} />
        </button>
        <button type="button" className="btn lg wide mt-2" onClick={() => navigate("/brine", true)}>
          Ask Brine instead
        </button>
      </>
    );
  }

  return (
    <div className="tank relative flex min-h-full flex-col items-center justify-center gap-4 px-4 py-16">
      <div className="absolute top-5 left-6 flex items-center gap-2.5">
        <BrineCube size={26} />
        <span className="wm">
          saltbe <span>brine</span>
        </span>
      </div>
      <section
        className="glass w-full max-w-[540px] px-6 pt-6 pb-5 sm:px-8"
        aria-label={`Set up Brine, step ${step + 1} of ${STEPS.length}: ${STEPS[step]}`}
      >
        <div
          className="flex gap-2"
          role="progressbar"
          aria-valuemin={1}
          aria-valuemax={STEPS.length}
          aria-valuenow={step + 1}
        >
          {STEPS.map((s, i) => (
            <i
              key={s}
              className={cn(
                "h-0.5 flex-1 rounded-full transition-colors duration-200",
                i <= step ? "bg-[var(--primary)]" : "bg-[rgb(var(--ink)/0.14)]",
              )}
            />
          ))}
        </div>
        <div key={step} className="view-in">
          <Hero step={step} />
          {body}
          {cta}
        </div>
        <div className="mt-3.5 flex items-center text-[12.5px]">
          {step > 0 ? (
            <button type="button" className="t3 flex items-center gap-1" onClick={() => setStep(step - 1)}>
              <Icon name="chev-l" size={13} /> Back
            </button>
          ) : null}
          <span className="flex-1" />
          {step < STEPS.length - 1 ? (
            <button type="button" className="t3" onClick={finish}>
              Skip setup
            </button>
          ) : null}
        </div>
      </section>
      <p className="sub text-[11.5px]">
        Step {step + 1} of {STEPS.length} · {STEPS[step]} · everything here can be changed later in Settings
      </p>
    </div>
  );
}
