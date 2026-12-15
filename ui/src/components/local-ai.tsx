import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api } from "../lib/api";
import { useFeedEvent } from "../lib/feed";
import {
  mergePull,
  modelName,
  pullActive,
  pullPercent,
  pullStep,
  type LocalAIStatus,
  type LocalModel,
  type ModelPull,
} from "../lib/local-ai";
import { useReadOnly } from "../lib/me";
import { formatBytes } from "../lib/sessions";
import { ConfirmSheet } from "./dialogs";
import { Icon } from "./icons";

/** The "Beta" mark on everything about local AI. */
export function BetaTag() {
  return <span className="tag beta">Beta</span>;
}

/** Settings → Local AI (beta): Ollama's state, installing and removing models. */
export function LocalAIPanel({ onError }: { onError: (m: string) => void }) {
  const [status, setStatus] = useState<LocalAIStatus | null>(null);
  const [pulls, setPulls] = useState<ModelPull[]>([]);
  const [removing, setRemoving] = useState<LocalModel | null>(null);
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
  useEffect(() => load(), [load]);
  useFeedEvent(
    "localai.pull",
    useCallback((d: unknown) => setPulls((list) => mergePull(list, d as ModelPull)), []),
  );
  useFeedEvent("localai.changed", load);

  if (!status) return <div className="card h-40 animate-pulse opacity-60" />;

  const remove = (m: LocalModel) =>
    void api
      .removeLocalModel(m.name)
      .then(load)
      .catch((e: Error) => onError(e.message));

  return (
    <>
      <div className="note" role="note">
        <Icon name="warn" size={15} />
        <span>
          <BetaTag /> Local AI is in beta and experimental. Models run on this computer with Ollama, so they are free
          and private, but they are much weaker than Claude, GPT or Gemini, and big ones need a lot of memory.
        </span>
      </div>
      <RuntimeCard status={status} readOnly={readOnly} onError={onError} onChanged={load} />
      {/* Filled by the hardware detection (GET /api/v1/local-ai/hardware). */}
      <section className="card p-4" aria-label="This computer" data-slot="local-ai-hardware">
        <p className="h3 text-[13.5px]">This computer</p>
        <p className="sub mt-0.5">Soon: memory, graphics card and processor, to know which models fit.</p>
      </section>
      {status.reachable ? (
        <>
          <InstallCard pulls={pulls} readOnly={readOnly} onError={onError} onPulls={setPulls} />
          <InstalledCard status={status} readOnly={readOnly} onRemove={setRemoving} />
        </>
      ) : null}
      {/* Filled by the curated list (recommended models and whether they fit). */}
      <section className="card p-4" aria-label="Recommended models" data-slot="local-ai-recommended">
        <p className="h3 text-[13.5px]">Recommended models</p>
        <p className="sub mt-0.5">Soon: a short list of good models, marked by how well they run on this computer.</p>
      </section>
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
}: {
  pulls: ModelPull[];
  readOnly: boolean;
  onError: (m: string) => void;
  onPulls: (f: (list: ModelPull[]) => ModelPull[]) => void;
}) {
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const name = modelName(text);
  const bad = text.trim() !== "" && name === null;
  const install = (e: FormEvent) => {
    e.preventDefault();
    if (!name) return;
    setBusy(true);
    api
      .pullLocalModel(name)
      .then((p) => {
        onPulls((list) => mergePull(list, p));
        setText("");
      })
      .catch((err: Error) => onError(err.message))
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
