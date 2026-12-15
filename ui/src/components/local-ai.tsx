import { useCallback, useEffect, useRef, useState, type FormEvent } from "react";
import { cn } from "../brand";
import { api } from "../lib/api";
import { useFeedEvent } from "../lib/feed";
import {
  backendLabel,
  contextLabel,
  fitReason,
  memoryLabel,
  mergePull,
  modelName,
  pullActive,
  pullPercent,
  pullStep,
  sortCatalog,
  verdictLabel,
  type CatalogModel,
  type FitView,
  type HardwareReport,
  type LocalAIStatus,
  type LocalCatalog,
  type LocalModel,
  type Machine,
  type ModelFacts,
  type ModelFit,
  type ModelKind,
  type ModelPull,
  type OtherRuntime,
  type SessionModels,
  splitSessionModels,
} from "../lib/local-ai";
import { useReadOnly } from "../lib/me";
import { formatBytes, plural } from "../lib/sessions";
import { ConfirmSheet } from "./dialogs";
import { Icon } from "./icons";

/** The "Beta" mark on everything about local AI. */
export function BetaTag() {
  return <span className="tag beta">Beta</span>;
}

/**
 * The model of a new local session (beta): installed models that can call
 * tools; the others are listed apart, with why they cannot be used.
 */
export function LocalModelPicker({
  value,
  onChange,
  onSettings,
  purpose = "session",
}: {
  value: string;
  onChange: (model: string) => void;
  /** Opens Settings → Local AI. */
  onSettings: () => void;
  purpose?: "session" | "chat";
}) {
  const [data, setData] = useState<SessionModels | null>(null);
  const [failed, setFailed] = useState<string | null>(null);
  useEffect(() => {
    api.localSessionModels().then(setData, (e: Error) => setFailed(e.message));
  }, []);
  const usable = (data?.models ?? []).find((m) => m.tools)?.name;
  useEffect(() => {
    if (!value && usable) onChange(usable);
  }, [value, usable, onChange]);
  return (
    <LocalModelChoice
      data={data}
      failed={failed}
      value={value}
      onChange={onChange}
      onSettings={onSettings}
      purpose={purpose}
    />
  );
}

/** What LocalModelPicker shows, once the models are known. */
export function LocalModelChoice({
  data,
  failed,
  value,
  onChange,
  onSettings,
  purpose,
}: {
  data: SessionModels | null;
  failed: string | null;
  value: string;
  onChange: (model: string) => void;
  onSettings: () => void;
  purpose: "session" | "chat";
}) {
  const { usable, other } = splitSessionModels(data?.models ?? []);
  const settings = (
    <button type="button" className="link" onClick={onSettings}>
      Settings → Local AI
    </button>
  );
  return (
    <div className="space-y-2">
      <div className="note" role="note">
        <Icon name="warn" size={15} />
        <span>
          <BetaTag />{" "}
          {purpose === "chat"
            ? "Experimental: a local model answers much worse than Claude, GPT or Gemini, and can get Brine's tools wrong. Check what it does."
            : "Experimental: Claude Code runs with a model on this computer instead of Claude. It is much weaker: expect mistakes, and check its work."}{" "}
          {data ? `Every local session gets ${contextLabel(data.context)} of context.` : null}
        </span>
      </div>
      {failed ? (
        <p className="sub c-red">{failed}</p>
      ) : !data ? (
        <div className="field h-9 animate-pulse opacity-60" />
      ) : data.blocked === "loopback" ? (
        <p className="sub">
          Local models are blocked with rootless Podman and slirp4netns: the container would reach every program
          listening on this computer&rsquo;s localhost. On Linux, Docker Engine does not need that.
        </p>
      ) : !data.enabled ? (
        <p className="sub">
          Local sessions need Brine&rsquo;s endpoint for containers, which is off (<code>--mcp-listen off</code>).
        </p>
      ) : data.error ? (
        <p className="sub">
          Ollama is not reachable ({data.error}). Check it in {settings}.
        </p>
      ) : usable.length === 0 ? (
        <p className="sub">No installed model can call tools, which coding agents need. Install one in {settings}.</p>
      ) : (
        <select
          value={value}
          onChange={(e) => onChange(e.target.value)}
          className="field mono"
          aria-label="Local model"
        >
          {usable.map((m) => (
            <option key={m.name} value={m.name}>
              {[m.name, m.details.parameter_size, formatBytes(m.size)].filter(Boolean).join(" · ")}
            </option>
          ))}
        </select>
      )}
      {other.length > 0 ? (
        <p className="sub text-[11.5px]">
          Not listed because they cannot call tools: <span className="mono">{other.map((m) => m.name).join(", ")}</span>
          .
        </p>
      ) : null}
    </div>
  );
}

/** Settings → Local AI (beta): Ollama's state, installing and removing models. */
export function LocalAIPanel({ onError }: { onError: (m: string) => void }) {
  const [status, setStatus] = useState<LocalAIStatus | null>(null);
  const [pulls, setPulls] = useState<ModelPull[]>([]);
  const [removing, setRemoving] = useState<LocalModel | null>(null);
  const [catalog, setCatalog] = useState<LocalCatalog | null>(null);
  const [hardware, setHardware] = useState<HardwareReport | null>(null);
  const readOnly = useReadOnly();

  const load = useCallback(
    () =>
      void api
        .localAI()
        .then((s) => {
          setStatus(s);
          setPulls(s.pulls);
        })
        .catch((e: Error) => onError(e.message)),
    [onError],
  );
  const loadCatalog = useCallback(
    () =>
      void api
        .localCatalog()
        .then(setCatalog)
        .catch((e: Error) => onError(e.message)),
    [onError],
  );
  // The raw detection only adds warnings to the card, so a failure is quiet.
  const loadHardware = useCallback(
    (refresh = false) =>
      api
        .localHardware(refresh)
        .then(setHardware)
        .catch(() => setHardware(null)),
    [],
  );
  const reload = useCallback(() => {
    load();
    loadCatalog();
    void loadHardware();
  }, [load, loadCatalog, loadHardware]);
  useEffect(() => reload(), [reload]);
  useFeedEvent(
    "localai.pull",
    useCallback((d: unknown) => setPulls((list) => mergePull(list, d as ModelPull)), []),
  );
  useFeedEvent("localai.changed", reload);

  if (!status) return <div className="card h-40 animate-pulse opacity-60" />;

  const remove = (m: LocalModel) =>
    void api
      .removeLocalModel(m.name)
      .then(reload)
      .catch((e: Error) => onError(e.message));
  /** Queues a download; resolves to whether it was accepted. */
  const install = (name: string) =>
    api
      .pullLocalModel(name)
      .then((p) => {
        setPulls((list) => mergePull(list, p));
        return true;
      })
      .catch((e: Error) => {
        onError(e.message);
        return false;
      });

  return (
    <>
      <div className="note" role="note">
        <Icon name="warn" size={15} />
        <span>
          <BetaTag /> Local AI is in beta and experimental. Models run on this computer with Ollama, so they are free
          and private, but they are much weaker than Claude, GPT or Gemini, and big ones need a lot of memory.
        </span>
      </div>
      <RuntimeCard status={status} readOnly={readOnly} onError={onError} onChanged={reload} />
      <HardwareCard catalog={catalog} hardware={hardware} onDetect={() => void loadHardware(true).then(loadCatalog)} />
      {status.reachable ? (
        <>
          <InstallCard pulls={pulls} readOnly={readOnly} onError={onError} onPulls={setPulls} onInstall={install} />
          <InstalledCard status={status} readOnly={readOnly} onRemove={setRemoving} />
        </>
      ) : null}
      <RecommendedCard
        catalog={catalog}
        pulls={pulls}
        canInstall={status.reachable && !readOnly}
        onInstall={(name) => void install(name)}
      />
      <OtherRuntimeCard readOnly={readOnly} onError={onError} />
      {removing ? (
        <ConfirmSheet
          title={`Remove ${removing.name}?`}
          body={`Its ${formatBytes(removing.size)} are deleted from this computer. You can install it again later.`}
          action="Remove model"
          danger
          onConfirm={() => remove(removing)}
          onClose={() => setRemoving(null)}
        />
      ) : null}
    </>
  );
}

/** Other runtimes (beta): an OpenAI-compatible server whose models Brine lists. */
function OtherRuntimeCard({ readOnly, onError }: { readOnly: boolean; onError: (m: string) => void }) {
  const [other, setOther] = useState<OtherRuntime | null>(null);
  const [url, setUrl] = useState("");
  const load = useCallback(
    () =>
      void api
        .localOther()
        .then((o) => {
          setOther(o);
          setUrl(o.url);
        })
        .catch((e: Error) => onError(e.message)),
    [onError],
  );
  useEffect(() => load(), [load]);
  if (!other) return null;
  const save = (e: FormEvent) => {
    e.preventDefault();
    void api
      .setLocalOther(url.trim())
      .then(load)
      .catch((err: Error) => onError(err.message));
  };
  return <OtherRuntimeView other={other} url={url} onUrl={setUrl} onSave={save} onCheck={load} readOnly={readOnly} />;
}

export function OtherRuntimeView({
  other,
  url,
  onUrl,
  onSave,
  onCheck,
  readOnly,
}: {
  other: OtherRuntime;
  url: string;
  onUrl: (v: string) => void;
  onSave: (e: FormEvent) => void;
  onCheck: () => void;
  readOnly: boolean;
}) {
  return (
    <section className="card" aria-label="Other runtimes">
      <div className="p-4 pb-2">
        <p className="h3 flex items-center gap-2 text-[13.5px]">
          Other runtimes <BetaTag />
        </p>
        <p className="sub mt-0.5">
          A server with the OpenAI-compatible API, such as LM Studio or llama.cpp&rsquo;s llama-server. Brine only lists
          its models: install and remove them in that app. Sessions and the chat use Ollama for now.
        </p>
      </div>
      {other.url ? (
        <div className="srow">
          <span className="ic">
            <Icon name={other.reachable ? "check" : "warn"} size={16} />
          </span>
          <div className="min-w-0 flex-1">
            <p className="h3 text-[13px]">{other.reachable ? plural(other.models.length, "model") : "Not reachable"}</p>
            <p className="sub mt-0.5 font-mono text-[11.5px]">
              {other.reachable ? other.models.map((m) => m.id).join(", ") || "—" : (other.error ?? other.url)}
            </p>
          </div>
          <button type="button" className="btn sm ghost" onClick={onCheck}>
            <Icon name="refresh" size={13} /> Check again
          </button>
        </div>
      ) : null}
      <form className="flex flex-wrap items-center gap-2 border-t border-[var(--line)] px-4 py-3" onSubmit={onSave}>
        <label className="sub text-[12px]" htmlFor="openai-url">
          Address
        </label>
        <input
          id="openai-url"
          className="field h-8 min-w-0 flex-1 font-mono text-[12px]"
          value={url}
          disabled={readOnly}
          placeholder="http://127.0.0.1:1234"
          onChange={(e) => onUrl(e.target.value)}
        />
        <button type="submit" className="btn sm" disabled={readOnly || url.trim() === other.url}>
          {url.trim() === "" && other.url ? "Remove" : "Save"}
        </button>
      </form>
    </section>
  );
}

function RuntimeCard({
  status,
  readOnly,
  onError,
  onChanged,
}: {
  status: LocalAIStatus;
  readOnly: boolean;
  onError: (m: string) => void;
  onChanged: () => void;
}) {
  const [url, setUrl] = useState(status.url);
  useEffect(() => setUrl(status.url), [status.url]);
  const save = (e: FormEvent) => {
    e.preventDefault();
    if (url.trim() === status.url) return onChanged();
    void api
      .setLocalAI(url.trim())
      .then(onChanged)
      .catch((err: Error) => onError(err.message));
  };
  return (
    <section className="card" aria-label="Ollama">
      <div className="srow">
        <span className="ic">
          <Icon name={status.reachable ? "check" : "warn"} size={16} />
        </span>
        <div className="min-w-0 flex-1">
          <p className="h3 text-[13.5px]">
            {status.reachable ? `Ollama ${status.version} is running` : "Ollama not found"}
          </p>
          <p className="sub mt-0.5 font-mono text-[11.5px]">{status.url}</p>
        </div>
        <button type="button" className="btn sm ghost" onClick={onChanged}>
          <Icon name="refresh" size={13} /> Check again
        </button>
      </div>
      {status.reachable ? null : (
        <div className="px-4 pb-4 text-[12.5px] leading-relaxed text-[var(--t2)]">
          <p>
            Brine uses Ollama to download and run local models. Install it on the computer running Brine (not in a
            container), start it, then check again.
          </p>
          <ul className="mt-2 list-disc pl-5">
            <li>
              Linux and WSL: <code>curl -fsSL https://ollama.com/install.sh | sh</code>
            </li>
            <li>macOS and Windows: the app from ollama.com/download</li>
          </ul>
          <p className="mt-2">
            It listens on {status.default_url}. Leave it there: Brine does not need it open to your network.
          </p>
          {status.error ? <p className="sub mt-2 font-mono text-[11px]">{status.error}</p> : null}
        </div>
      )}
      <form className="flex flex-wrap items-center gap-2 border-t border-[var(--line)] px-4 py-3" onSubmit={save}>
        <label className="sub text-[12px]" htmlFor="ollama-url">
          Address
        </label>
        <input
          id="ollama-url"
          className="field h-8 min-w-0 flex-1 font-mono text-[12px]"
          value={url}
          disabled={readOnly}
          placeholder={status.default_url}
          onChange={(e) => setUrl(e.target.value)}
        />
        <button type="submit" className="btn sm" disabled={readOnly || url.trim() === status.url}>
          Save
        </button>
      </form>
    </section>
  );
}

function InstallCard({
  pulls,
  readOnly,
  onError,
  onPulls,
  onInstall,
}: {
  pulls: ModelPull[];
  readOnly: boolean;
  onError: (m: string) => void;
  onPulls: (f: (list: ModelPull[]) => ModelPull[]) => void;
  onInstall: (name: string) => Promise<boolean>;
}) {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const name = modelName(text);
  const bad = text.trim() !== "" && name === null;
  const estimate = useEstimate(name);
  const install = (e: FormEvent) => {
    e.preventDefault();
    if (!name) return;
    setBusy(true);
    void onInstall(name)
      .then((ok) => ok && setText(""))
      .finally(() => setBusy(false));
  };
  const cancel = (p: ModelPull) =>
    void api
      .cancelLocalPull(p.name)
      .then(() => {
        if (!pullActive(p)) onPulls((list) => list.filter((x) => x.name !== p.name));
      })
      .catch((err: Error) => onError(err.message));
  return (
    <section className="card" aria-label="Install a model">
      <form className="p-4" onSubmit={install}>
        <label className="h3 text-[13.5px]" htmlFor="model-name">
          Install a model
        </label>
        <p className="sub mt-0.5">
          Any model from the Ollama library, by name and size, such as qwen3:14b. Downloads run one at a time.
        </p>
        <div className="mt-3 flex gap-2">
          <input
            id="model-name"
            className="field h-9 min-w-0 flex-1 font-mono text-[12.5px]"
            value={text}
            disabled={readOnly}
            placeholder="qwen3:14b"
            autoComplete="off"
            spellCheck={false}
            aria-invalid={bad}
            aria-describedby={bad ? "model-name-error" : undefined}
            onChange={(e) => setText(e.target.value)}
          />
          <button type="submit" className="btn primary" disabled={readOnly || busy || !name}>
            <Icon name="plus" size={14} /> Install
          </button>
        </div>
        {bad ? (
          <p id="model-name-error" className="mt-1.5 text-[12px] text-[var(--danger)]">
            Not a model name. Use name:tag, such as qwen3:14b or hf.co/user/repo:Q4_K_M.
          </p>
        ) : null}
        {name ? <EstimateLine name={name} estimate={estimate} /> : null}
      </form>
      {pulls.length ? (
        <ul className="divide border-t border-[var(--line)]" aria-label="Downloads">
          {pulls.map((p) => (
            <PullRow key={p.name} p={p} readOnly={readOnly} onCancel={() => cancel(p)} />
          ))}
        </ul>
      ) : null}
    </section>
  );
}

function PullRow({ p, readOnly, onCancel }: { p: ModelPull; readOnly: boolean; onCancel: () => void }) {
  const pct = pullPercent(p);
  const active = pullActive(p);
  return (
    <li className="srow">
      <div className="min-w-0 flex-1">
        <div className="flex items-baseline gap-2">
          <p className="trunc font-mono text-[12.5px] text-[var(--t1)]">{p.name}</p>
          <span className="flex-1" />
          <span className="font-mono text-[11px] whitespace-nowrap text-[var(--t3)]">
            {p.total > 0 && active ? `${formatBytes(p.completed)} / ${formatBytes(p.total)}` : null}
            {pct !== null && active ? ` · ${pct}%` : null}
          </span>
        </div>
        {active ? (
          <div
            className={pct === null ? "progress wait" : "progress"}
            role="progressbar"
            aria-label={`Downloading ${p.name}`}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={pct ?? undefined}
          >
            <i style={{ width: `${pct ?? 100}%` }} />
          </div>
        ) : null}
        <p className={p.state === "failed" ? "mt-1 text-[11.5px] text-[var(--danger)]" : "sub mt-1 text-[11.5px]"}>
          {pullStep(p)}
        </p>
      </div>
      {readOnly ? null : (
        <button
          type="button"
          className="btn sm ghost"
          aria-label={active ? `Cancel ${p.name}` : `Clear ${p.name}`}
          onClick={onCancel}
        >
          {active ? "Cancel" : <Icon name="x" size={13} />}
        </button>
      )}
    </li>
  );
}

function InstalledCard({
  status,
  readOnly,
  onRemove,
}: {
  status: LocalAIStatus;
  readOnly: boolean;
  onRemove: (m: LocalModel) => void;
}) {
  const loaded = new Set(status.loaded.map((m) => m.name));
  const total = status.models.reduce((n, m) => n + m.size, 0);
  return (
    <section className="card" aria-label="Installed models">
      <div className="flex items-baseline gap-3 p-4 pb-2">
        <p className="h3 text-[13.5px]">Installed models</p>
        <span className="flex-1" />
        {status.models.length ? <span className="sub font-mono text-[11.5px]">{formatBytes(total)}</span> : null}
      </div>
      {status.models.length ? (
        <ul className="divide">
          {status.models.map((m) => (
            <li key={m.name} className="srow">
              <div className="min-w-0 flex-1">
                <p className="flex items-center gap-2">
                  <span className="trunc font-mono text-[12.5px] text-[var(--t1)]">{m.name}</span>
                  {loaded.has(m.name) ? <span className="tag">In memory</span> : null}
                </p>
                <p className="sub mt-0.5 text-[11.5px]">
                  {[m.details.family, m.details.parameter_size, m.details.quantization_level]
                    .filter(Boolean)
                    .join(" · ")}
                </p>
              </div>
              <span className="w-16 text-right font-mono text-[12px] text-[var(--t2)]">{formatBytes(m.size)}</span>
              {readOnly ? null : (
                <button
                  type="button"
                  className="btn sm ghost"
                  aria-label={`Remove ${m.name}`}
                  onClick={() => onRemove(m)}
                >
                  <Icon name="trash" size={13} />
                </button>
              )}
            </li>
          ))}
        </ul>
      ) : (
        <p className="sub px-4 pb-4">No models yet. Install one above.</p>
      )}
    </section>
  );
}

type Estimate = { name: string; view?: FitView; error?: string } | null;

/** useEstimate asks how a typed model would run here, once typing pauses. */
function useEstimate(name: string | null): Estimate {
  const [got, setGot] = useState<Estimate>(null);
  const latest = useRef<string | null>(null);
  useEffect(() => {
    latest.current = name;
    if (!name) return;
    const t = setTimeout(() => {
      api
        .localFit(name)
        .then((view) => latest.current === name && setGot({ name, view }))
        .catch((e: Error) => latest.current === name && setGot({ name, error: e.message }));
    }, 600);
    return () => clearTimeout(t);
  }, [name]);
  return got && got.name === name ? got : null;
}

function EstimateLine({ name, estimate }: { name: string; estimate: Estimate }) {
  if (!estimate)
    return (
      <p className="sub mt-2 text-[12px]" aria-live="polite">
        Checking {name}…
      </p>
    );
  if (estimate.error)
    return (
      <p className="sub mt-2 text-[12px]" aria-live="polite">
        No estimate: {estimate.error}
      </p>
    );
  const v = estimate.view;
  if (!v) return null;
  return (
    <div className="mt-2 flex flex-wrap items-center gap-2 text-[12px]" aria-live="polite">
      <FitBadge fit={v.fit} />
      <span className="sub">
        {factsLine(v.facts)}
        {" · "}
        {fitReason(v.fit)}
        {v.fit.need_bytes > 0
          ? ` Needs about ${memoryLabel(v.fit.need_bytes)} with ${contextLabel(v.fit.context)} of context.`
          : null}
      </span>
      {v.facts.tools ? null : (
        <span className="sub text-[var(--danger)]">It cannot call tools, so coding agents cannot use it.</span>
      )}
    </div>
  );
}

function FitBadge({ fit }: { fit: ModelFit }) {
  return (
    <span className={cn("chip sm", fit.verdict === "unknown" ? "paused" : `fit-${fit.verdict}`)}>
      <i className="dot" />
      {verdictLabel(fit.verdict)}
    </span>
  );
}

function factsLine(f: ModelFacts): string {
  return [f.params, f.quant, formatBytes(f.size_bytes)].filter(Boolean).join(" · ");
}

const KIND_LABEL: Record<ModelKind, string> = {
  coding: "Coding",
  general: "General",
  reasoning: "Reasoning",
};

/** The hardware detection's warnings, and a way to detect again. */
function HardwareNotes({ hardware, onDetect }: { hardware?: HardwareReport | null; onDetect?: () => void }) {
  const warnings = hardware?.warnings ?? [];
  return (
    <>
      {hardware?.in_container ? (
        <p className="sub mt-2 text-[11.5px]">Brine runs inside a container, so this may not be the whole computer.</p>
      ) : null}
      {warnings.length > 0 ? (
        <ul className="sub mt-2 list-disc pl-4 text-[11.5px]" aria-label="Hardware notes">
          {warnings.map((w) => (
            <li key={w}>{w}</li>
          ))}
        </ul>
      ) : null}
      {onDetect ? (
        <button type="button" className="btn sm ghost mt-2" onClick={onDetect}>
          Detect again
        </button>
      ) : null}
    </>
  );
}

export function HardwareCard({
  catalog,
  hardware,
  onDetect,
}: {
  catalog: LocalCatalog | null;
  hardware?: HardwareReport | null;
  onDetect?: () => void;
}) {
  if (!catalog) return <div className="card h-24 animate-pulse opacity-60" />;
  const m: Machine | null = catalog.machine;
  if (!m)
    return (
      <section className="card p-4" aria-label="This computer">
        <p className="h3 text-[13.5px]">This computer</p>
        <p className="sub mt-0.5">
          Brine could not read this computer&rsquo;s hardware, so it cannot say which models fit.
          {catalog.machine_error ? ` (${catalog.machine_error})` : null}
        </p>
        <HardwareNotes hardware={hardware} onDetect={onDetect} />
      </section>
    );
  const gpu = m.backend === "cuda" || m.backend === "rocm" || m.backend === "metal";
  const cells = [
    { k: "Runs on", v: backendLabel(m.backend), sub: gpu ? m.gpu : m.cpu },
    {
      k: "Memory",
      v: memoryLabel(m.ram_total_bytes),
      sub: m.ram_available_bytes > 0 ? `${memoryLabel(m.ram_available_bytes)} free now` : undefined,
    },
    gpu
      ? {
          k: m.backend === "metal" ? "For the GPU" : "Graphics memory",
          v: memoryLabel(m.gpu_budget_bytes),
          sub:
            m.backend === "metal"
              ? "The share of memory macOS lets the GPU use"
              : `of ${memoryLabel(m.vram_total_bytes)}, some kept for the screen`,
        }
      : { k: "Processor", v: m.cores ? `${m.cores} cores` : "—", sub: m.cpu },
  ];
  return (
    <section className="card p-4" aria-label="This computer">
      <p className="h3 text-[13.5px]">This computer</p>
      <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-3">
        {cells.map((c) => (
          <div key={c.k} className="min-w-0">
            <p className="label">{c.k}</p>
            <p className="mt-1 font-mono text-[14px] text-[var(--t1)]">{c.v}</p>
            {c.sub ? <p className="sub trunc text-[11.5px]">{c.sub}</p> : null}
          </div>
        ))}
      </div>
      <HardwareNotes hardware={hardware} onDetect={onDetect} />
    </section>
  );
}

export function RecommendedCard({
  catalog,
  pulls,
  canInstall,
  onInstall,
}: {
  catalog: LocalCatalog | null;
  pulls: ModelPull[];
  canInstall: boolean;
  onInstall: (name: string) => void;
}) {
  if (!catalog) return <div className="card h-40 animate-pulse opacity-60" />;
  const pulling = new Set(pulls.filter(pullActive).map((p) => p.name));
  return (
    <section className="card" aria-label="Recommended models">
      <div className="p-4 pb-2">
        <p className="h3 flex items-center gap-2 text-[13.5px]">
          Recommended models <BetaTag />
        </p>
        <p className="sub mt-0.5">
          Picked for coding agents: all of them can call tools. Estimated for {contextLabel(catalog.context)} of
          context, which agents need; it is an estimate, not a promise.
        </p>
      </div>
      <ul className="divide">
        {sortCatalog(catalog.models).map((m: CatalogModel) => (
          <li key={m.name} className="srow">
            <div className="min-w-0 flex-1">
              <p className="flex flex-wrap items-center gap-2">
                <span className="h3 text-[13px]">{m.title}</span>
                <span className="tag">{KIND_LABEL[m.kind]}</span>
                <FitBadge fit={m.fit} />
              </p>
              <p className="sub mt-0.5 font-mono text-[11.5px]">
                {m.name} · {factsLine(m.facts)}
              </p>
              <p className="sub mt-0.5 text-[11.5px]">
                {fitReason(m.fit)}
                {m.fit.need_bytes > 0 ? ` Needs about ${memoryLabel(m.fit.need_bytes)}.` : null}
              </p>
            </div>
            {m.installed ? (
              <span className="tag">Installed</span>
            ) : pulling.has(m.name) ? (
              <span className="tag">Downloading</span>
            ) : (
              <button
                type="button"
                className="btn sm"
                disabled={!canInstall || m.fit.verdict === "no"}
                aria-label={`Install ${m.name}`}
                onClick={() => onInstall(m.name)}
              >
                <Icon name="plus" size={13} /> Install
              </button>
            )}
          </li>
        ))}
      </ul>
    </section>
  );
}
