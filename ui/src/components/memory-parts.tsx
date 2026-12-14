// The parts of the Memory page and of Settings → Memory that only render what
// they are given (no live state), so they can be tested on their own.
import { cn } from "../brand";
import { useState, type FormEvent, type ReactNode } from "react";
import { api } from "../lib/api";
import {
  connectedWhy,
  countMemories,
  FORGET_NOTE,
  KIND_CHIP,
  KIND_LABEL,
  KINDS,
  SECRET_NOTE,
  writtenBy,
  type Connected,
  type Hit,
  type Memory,
  type MemoryFilter,
  type MemoryKind,
  type MemorySettings,
  type MemoryStatus,
  type Source,
} from "../lib/memory";
import { language } from "../lib/i18n";
import { navigate } from "../lib/router";
import { formatBytes, plural } from "../lib/sessions";
import { ConfirmSheet } from "./dialogs";
import { Icon, type IconName } from "./icons";
import { Field, Sheet } from "./sheet";
import { Switch } from "./status";

export function KindChip({ kind, sm }: { kind: MemoryKind; sm?: boolean }) {
  return <span className={cn("chip", KIND_CHIP[kind], sm && "sm")}>{KIND_LABEL[kind]}</span>;
}

const projectLabel = (m: Pick<Memory, "project_name">) => m.project_name || "no project";

// ---------- the list ----------

/** The project and kind chips above the list. */
export function MemoryFilters({
  filter,
  projects,
  onChange,
}: {
  filter: MemoryFilter;
  /** Projects that have memories. */
  projects: { id: string; name: string; count: number }[];
  onChange: (f: MemoryFilter) => void;
}) {
  return (
    <div className="space-y-2">
      {projects.length > 1 || filter.project ? (
        <div
          className="flex items-center gap-2 overflow-x-auto pb-1 [scrollbar-width:none]"
          role="toolbar"
          aria-label="Filter by project"
        >
          <button
            type="button"
            className="pill"
            aria-pressed={!filter.project}
            onClick={() => onChange({ ...filter, project: "" })}
          >
            All projects
          </button>
          {projects.map((p) => (
            <button
              key={p.id}
              type="button"
              className="pill"
              aria-pressed={filter.project === p.id}
              onClick={() => onChange({ ...filter, project: p.id })}
            >
              {p.name} <span className="n">{p.count}</span>
            </button>
          ))}
        </div>
      ) : null}
      <div
        className="flex items-center gap-2 overflow-x-auto pb-1 [scrollbar-width:none]"
        role="toolbar"
        aria-label="Filter by kind"
      >
        <button
          type="button"
          className="pill"
          aria-pressed={!filter.kind}
          onClick={() => onChange({ ...filter, kind: "" })}
        >
          All kinds
        </button>
        {KINDS.map((k) => (
          <button
            key={k}
            type="button"
            className="pill"
            aria-pressed={filter.kind === k}
            onClick={() => onChange({ ...filter, kind: k })}
          >
            {KIND_LABEL[k]}
          </button>
        ))}
      </div>
    </div>
  );
}

export function MemoryCard({ m, now, onOpen }: { m: Memory | Hit; now: number; onOpen: (id: string) => void }) {
  const why = "why" in m && Array.isArray(m.why) ? m.why : [];
  return (
    <li>
      <button
        type="button"
        className="card block w-full px-4 py-3 text-left hover:bg-[rgb(var(--ink)/0.03)]"
        onClick={() => onOpen(m.id)}
      >
        <div className="flex items-center gap-2">
          <KindChip kind={m.kind} sm />
          {why.length ? <span className="sub trunc text-[11.5px]">matched: {why.join(", ")}</span> : null}
          <span className="flex-1" />
          {m.pinned ? (
            <span className="text-[var(--t2)]" title="Pinned" aria-label="Pinned">
              <Icon name="pin" size={14} />
            </span>
          ) : null}
        </div>
        {/* Written by agents: shown as plain text, never as HTML. */}
        <p className="mt-2 line-clamp-3 text-[13.5px] whitespace-pre-wrap text-[var(--t1)]">{m.body}</p>
        <p className="sub trunc mt-1.5">
          {projectLabel(m)}
          {"other_project" in m && m.other_project ? " (other project)" : ""} · {writtenBy(m, now)}
        </p>
      </button>
    </li>
  );
}

export function MemoryList({
  list,
  now,
  onOpen,
}: {
  list: readonly (Memory | Hit)[];
  now: number;
  onOpen: (id: string) => void;
}) {
  return (
    <ul className="space-y-2" aria-label="Memories">
      {list.map((m) => (
        <MemoryCard key={m.id} m={m} now={now} onOpen={onOpen} />
      ))}
    </ul>
  );
}

/** Nothing to show: says what memory is, or that the filter hides everything. */
export function MemoryEmpty({ filtered, onAdd }: { filtered: boolean; onAdd?: () => void }) {
  if (filtered) return <p className="sub mt-10 text-center">No memories match.</p>;
  return (
    <section className="mt-16 text-center">
      <div className="tile mx-auto">
        <Icon name="memory" size={20} />
      </div>
      <h2 className="h2 mt-4">Nothing remembered yet</h2>
      <p className="sub mx-auto mt-1 max-w-sm">
        Memory keeps short notes about what was decided, fixed and learned in each project, so a new session starts
        knowing them. Sessions and tasks write them as they work; you can add your own.
      </p>
      {onAdd ? (
        <button type="button" className="btn primary mt-5" onClick={onAdd}>
          <Icon name="plus" size={14} /> Add a memory
        </button>
      ) : null}
    </section>
  );
}

// ---------- the detail ----------

export function MemorySource({ source }: { source: Source }) {
  if (!source.session && !source.task) return <p className="sub">Written here, not in a session.</p>;
  return (
    <ul className="card divide">
      {source.session ? (
        <li className="flex items-center gap-3 px-4 py-2.5 text-[13px]">
          <Icon name="term" size={15} className="text-[var(--t3)]" />
          <span className="text-[var(--t3)]">Session</span>
          {source.session.gone ? (
            <span className="trunc mono text-[var(--t4)]" title="This session no longer exists">
              {source.session.name}
            </span>
          ) : (
            <button
              type="button"
              className="link trunc mono"
              onClick={() => navigate(`/s/${encodeURIComponent(source.session!.name)}`)}
            >
              {source.session.name}
            </button>
          )}
        </li>
      ) : null}
      {source.task ? (
        <li className="flex items-center gap-3 px-4 py-2.5 text-[13px]">
          <Icon name="check" size={15} className="text-[var(--t3)]" />
          <span className="text-[var(--t3)]">Task</span>
          <button
            type="button"
            className="link trunc mono"
            onClick={() => navigate(`/tasks/${encodeURIComponent(source.task!)}`)}
          >
            {source.task}
          </button>
        </li>
      ) : null}
    </ul>
  );
}

export function ConnectedList({ list, onOpen }: { list: readonly Connected[]; onOpen: (id: string) => void }) {
  if (!list.length) return <p className="sub">Nothing connected yet.</p>;
  return (
    <ul className="card divide overflow-hidden">
      {list.map((c) => (
        <li key={c.id}>
          <button
            type="button"
            className="block w-full px-4 py-2.5 text-left hover:bg-[rgb(var(--ink)/0.03)]"
            onClick={() => onOpen(c.id)}
          >
            <span className="flex items-center gap-2">
              <KindChip kind={c.kind} sm />
              <span className="sub trunc">{connectedWhy(c)}</span>
            </span>
            <span className="mt-1 line-clamp-2 block text-[13px] text-[var(--t2)]">{c.body}</span>
          </button>
        </li>
      ))}
    </ul>
  );
}

export function MemoryDetailView({
  m,
  connected,
  source,
  now,
  readOnly,
  onOpen,
  onEdit,
  onPin,
  onForget,
}: {
  m: Memory;
  connected: readonly Connected[];
  source: Source;
  now: number;
  readOnly?: boolean;
  onOpen: (id: string) => void;
  onEdit: () => void;
  onPin: (pinned: boolean) => void;
  onForget: () => void;
}) {
  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-2">
        <KindChip kind={m.kind} />
        {m.pinned ? (
          <span className="sub inline-flex items-center gap-1">
            <Icon name="pin" size={13} /> Pinned
          </span>
        ) : null}
        <span className="sub">
          {projectLabel(m)} · {writtenBy(m, now)}
        </span>
      </div>
      <p className="card px-4 py-3 text-[13.5px] whitespace-pre-wrap text-[var(--t1)]">{m.body}</p>
      {m.files?.length ? (
        <p className="flex flex-wrap gap-1.5">
          {m.files.map((f) => (
            <span key={f} className="code">
              {f}
            </span>
          ))}
        </p>
      ) : null}
      <section aria-label="Source">
        <h3 className="label mb-2">Source</h3>
        <MemorySource source={source} />
      </section>
      <section aria-label="Connected">
        <h3 className="label mb-2">Connected</h3>
        <ConnectedList list={connected} onOpen={onOpen} />
      </section>
      {readOnly ? null : (
        <div className="grid grid-cols-3 gap-2">
          <button type="button" className="btn" onClick={onEdit}>
            Edit
          </button>
          <button type="button" className="btn" onClick={() => onPin(!m.pinned)}>
            <Icon name="pin" size={14} /> {m.pinned ? "Unpin" : "Pin"}
          </button>
          <button type="button" className="btn danger" onClick={onForget}>
            <Icon name="trash" size={14} /> Forget
          </button>
        </div>
      )}
    </div>
  );
}

/** Forget asks once. */
export function ForgetMemorySheet({ onConfirm, onClose }: { onConfirm: () => void; onClose: () => void }) {
  return (
    <ConfirmSheet
      title="Forget this memory?"
      body={FORGET_NOTE}
      action="Forget"
      danger
      onConfirm={onConfirm}
      onClose={onClose}
    />
  );
}

// ---------- writing ----------

function KindPicker({ kind, onChange }: { kind: MemoryKind; onChange: (k: MemoryKind) => void }) {
  return (
    <fieldset className="min-w-0">
      <legend className="label mb-2">Kind</legend>
      <div className="flex flex-wrap gap-2">
        {KINDS.map((k) => (
          <button key={k} type="button" className="pill" aria-pressed={kind === k} onClick={() => onChange(k)}>
            {KIND_LABEL[k]}
          </button>
        ))}
      </div>
    </fieldset>
  );
}

function SecretNote() {
  return (
    <div className="note">
      <Icon name="lock" size={15} />
      <span>{SECRET_NOTE}</span>
    </div>
  );
}

/** What the server said about a write, when there is something to say. */
export function writeNotice(r: { duplicate?: boolean; redacted?: number; dropped?: number }): string {
  const out: string[] = [];
  if (r.duplicate) out.push("The same memory was already there, so it was kept once.");
  if (r.redacted) out.push(`Brine removed ${plural(r.redacted, "thing")} that looked like a secret.`);
  if (r.dropped) out.push(`${countMemories(r.dropped, true)} went to stay under the limits.`);
  return out.join(" ");
}

export function AddMemorySheet({
  projects,
  initialProject,
  onClose,
}: {
  projects: readonly { id: string; name: string }[];
  /** Project id. */
  initialProject?: string;
  onClose: () => void;
}) {
  const [kind, setKind] = useState<MemoryKind>("note");
  const [project, setProject] = useState(initialProject || projects[0]?.id || "");
  const [body, setBody] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  // Only a note may belong to no project.
  const needsProject = kind !== "note" && !project;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!body.trim() || needsProject) return;
    setBusy(true);
    setError(null);
    api
      .addMemory({ kind, project, body: body.trim() })
      .then((r) => {
        const n = writeNotice(r);
        if (n) setNotice(n);
        else onClose();
      })
      .catch((err: Error) => setError(err.message))
      .finally(() => setBusy(false));
  };
  if (notice)
    return (
      <Sheet title="Remembered" onClose={onClose}>
        <div className="note mb-5">
          <Icon name="info" size={15} />
          <span>{notice}</span>
        </div>
        <button type="button" className="btn primary lg wide" onClick={onClose}>
          Done
        </button>
      </Sheet>
    );
  return (
    <Sheet title="Add a memory" onClose={onClose} wide>
      <form onSubmit={submit} className="space-y-5">
        <KindPicker
          kind={kind}
          onChange={(k) => {
            setKind(k);
            if (k !== "note" && !project) setProject(projects[0]?.id ?? "");
          }}
        />
        <Field label="Project">
          <select value={project} onChange={(e) => setProject(e.target.value)} className="field" aria-label="Project">
            {kind === "note" ? <option value="">No project</option> : null}
            {projects.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </Field>
        <Field label="What should be remembered?">
          <textarea
            value={body}
            onChange={(e) => setBody(e.target.value)}
            rows={5}
            maxLength={2000}
            required
            autoCapitalize="sentences"
            className="field"
            disabled={busy}
          />
        </Field>
        <SecretNote />
        {error ? (
          <div className="note c-red" role="alert">
            <Icon name="info" size={15} />
            <span>{error}</span>
          </div>
        ) : null}
        <button type="submit" className="btn primary lg wide" disabled={busy || !body.trim() || needsProject}>
          {busy ? "Saving…" : "Remember"}
        </button>
      </form>
    </Sheet>
  );
}

export function EditMemorySheet({
  m,
  onSave,
  onClose,
}: {
  m: Memory;
  onSave: (patch: { kind: MemoryKind; body: string }) => Promise<unknown>;
  onClose: () => void;
}) {
  const [kind, setKind] = useState<MemoryKind>(m.kind);
  const [body, setBody] = useState(m.body);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (!body.trim()) return;
    setBusy(true);
    setError(null);
    onSave({ kind, body: body.trim() })
      .then(onClose)
      .catch((err: Error) => {
        setError(err.message);
        setBusy(false);
      });
  };
  return (
    <Sheet title="Edit memory" onClose={onClose} wide>
      <form onSubmit={submit} className="space-y-5">
        <KindPicker kind={kind} onChange={setKind} />
        <Field label="Text">
          <textarea
            value={body}
            onChange={(e) => setBody(e.target.value)}
            rows={6}
            maxLength={2000}
            required
            className="field"
            disabled={busy}
          />
        </Field>
        <SecretNote />
        {error ? (
          <div className="note c-red" role="alert">
            <Icon name="info" size={15} />
            <span>{error}</span>
          </div>
        ) : null}
        <div className="flex justify-end gap-2">
          <button type="button" className="btn" onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className="btn primary" disabled={busy || !body.trim()}>
            {busy ? "Saving…" : "Save"}
          </button>
        </div>
      </form>
    </Sheet>
  );
}

// ---------- Settings → Memory ----------

function SRow({ icon, title, sub, right }: { icon: IconName; title: ReactNode; sub?: ReactNode; right?: ReactNode }) {
  return (
    <div className="srow">
      <span className="ic">
        <Icon name={icon} size={16} />
      </span>
      <div className="min-w-0 flex-1">
        <p className="h3 text-[13.5px]">{title}</p>
        {sub ? <div className="sub mt-0.5">{sub}</div> : null}
      </div>
      {right}
    </div>
  );
}

/** What memory never holds, shown whether it is on or off. */
export const NEVER_STORED =
  "Never stored: passwords, keys and tokens are removed before a memory is written, whoever writes it, and Brine never copies a terminal or a diff into memory by itself. Memory stays in one file on this computer; nothing leaves it.";

export function MemorySettingsView({
  settings,
  status,
  projects,
  readOnly,
  brief,
  onEnabled,
  onBrief,
  onPreview,
  onForgetProject,
  onForgetAll,
}: {
  settings: MemorySettings;
  status: MemoryStatus | null;
  /** Every project, to preview its brief or forget it. */
  projects: readonly { id: string; name: string }[];
  readOnly?: boolean;
  /** The brief shown by Preview, for the picked project. */
  brief: { project: string; text: string } | null;
  onEnabled: (on: boolean) => void;
  onBrief: (on: boolean) => void;
  onPreview: (project: string) => void;
  onForgetProject: (project: { id: string; name: string }) => void;
  onForgetAll: () => void;
}) {
  const [picked, setPicked] = useState("");
  const project = projects.find((p) => p.id === picked) ?? projects[0];
  const on = settings.enabled;
  return (
    <>
      <section className="card divide">
        <SRow
          icon="memory"
          title="Remember what sessions did"
          sub={
            on
              ? "Sessions, tasks and the Brine agent keep short notes about what was decided and fixed, and find them again later."
              : "Off. Nothing is written or read. Turning it on creates the memory file; turning it off leaves it as it is."
          }
          right={<Switch on={on} label="Memory" disabled={readOnly} onChange={onEnabled} />}
        />
        {on ? (
          <SRow
            icon="spark"
            title="Give new sessions a short brief"
            sub="A few lines of what Brine remembers about the project, sent as a new session or task starts."
            right={
              <Switch
                on={settings.brief}
                label="Give new sessions a short brief"
                disabled={readOnly}
                onChange={onBrief}
              />
            }
          />
        ) : null}
        {on ? (
          <SRow
            icon="disk"
            title="Size"
            sub={
              status ? (
                <span>
                  {countMemories(status.total)} · {formatBytes(status.file_bytes)}
                  {status.limits?.Total ? ` · at most ${status.limits.Total.toLocaleString(language)}` : ""}
                </span>
              ) : (
                "…"
              )
            }
          />
        ) : null}
      </section>
      {on && status?.warn ? (
        <div className="note bad" role="status">
          <Icon name="warn" size={15} />
          <span>The memory file is getting large. Forget what you no longer need.</span>
        </div>
      ) : null}
      {on && projects.length && project ? (
        <section className="card p-4" aria-label="One project">
          <div className="flex flex-wrap items-center gap-2">
            <select
              className="field h-8 w-auto min-w-0 flex-1"
              value={project.id}
              aria-label="Project"
              onChange={(e) => setPicked(e.target.value)}
            >
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </select>
            <button type="button" className="btn" onClick={() => onPreview(project.id)}>
              <Icon name="eye" size={14} /> Preview the brief
            </button>
            {readOnly ? null : (
              <button type="button" className="btn danger" onClick={() => onForgetProject(project)}>
                Forget this project
              </button>
            )}
          </div>
          {brief && brief.project === project.id ? (
            brief.text ? (
              <pre className="mono mt-3 rounded-[var(--r-md)] bg-[rgb(var(--ink)/0.05)] px-3 py-2.5 text-[12px] whitespace-pre-wrap text-[var(--t2)]">
                {brief.text}
              </pre>
            ) : (
              <p className="sub mt-3">Nothing to brief yet for this project.</p>
            )
          ) : null}
        </section>
      ) : null}
      {on && !readOnly ? (
        <section className="card">
          <SRow
            icon="trash"
            title="Forget everything"
            sub="Deletes the memory file and starts an empty one."
            right={
              <button type="button" className="btn danger" onClick={onForgetAll}>
                Forget everything
              </button>
            }
          />
        </section>
      ) : null}
      <div className="note">
        <Icon name="lock" size={15} />
        <span>{NEVER_STORED}</span>
      </div>
    </>
  );
}

export const FORGET_ALL_NOTE =
  "Every memory of every project is deleted from the file, not hidden. Sessions and their work are not touched. This cannot be undone.";

export function forgetProjectNote(name: string): string {
  return `Every memory about ${name} is deleted from the file, not hidden. This cannot be undone.`;
}
