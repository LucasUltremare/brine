import { cn } from "../brand";
import { useState } from "react";
import { useAgentInfo, useDigest, usePlan } from "../lib/agent";
import { api, type Digest, type DigestEntry, type Plan, type PlanStep } from "../lib/api";
import {
  activityText,
  clock,
  editedSteps,
  parsePaste,
  progress,
  stepsText,
  stepStatus,
  UNDO_NOTE,
  windowText,
} from "../lib/autopilot";
import { locale } from "../lib/i18n";
import { useReadOnly } from "../lib/me";
import { plural } from "../lib/sessions";
import { navigate } from "../lib/router";
import { ConfirmSheet } from "./dialogs";
import { Icon } from "./icons";
import { Field, Sheet } from "./sheet";

/** Stop autopilot: sessions keep running, Brine goes back to Assist. */
export function StopAutopilot({ onError }: { onError: (m: string) => void }) {
  const { info, set } = useAgentInfo();
  const readOnly = useReadOnly();
  const [busy, setBusy] = useState(false);
  if (info?.mode !== "autopilot" || readOnly) return null;
  const stop = () => {
    setBusy(true);
    api
      .setAutonomy("assist")
      .then(set)
      .catch((e: Error) => onError(e.message))
      .finally(() => setBusy(false));
  };
  return (
    <button
      type="button"
      className="btn sm danger"
      disabled={busy}
      onClick={stop}
      title="Sessions keep running. Brine stops answering and goes back to Assist."
      aria-label="Stop autopilot"
    >
      <Icon name="stop" size={13} /> <span className="hidden sm:inline">Stop autopilot</span>
    </button>
  );
}

const STEP_DOT: Record<PlanStep["state"], string> = {
  done: "bg-[var(--green)] text-[var(--on-primary)]",
  doing: "border border-[var(--green)] text-[var(--green)]",
  blocked: "bg-[var(--wait)] text-[#17100a]",
  todo: "border border-[var(--line-2)] text-[var(--t4)]",
};

const SEGMENT: Record<PlanStep["state"], string> = {
  done: "bg-[var(--t2)]",
  doing: "bg-[var(--green)]",
  blocked: "bg-[var(--wait)]",
  todo: "bg-[rgb(var(--ink)/0.1)]",
};

function StepRow({ s, compact }: { s: PlanStep; compact?: boolean }) {
  const status = stepStatus(s);
  return (
    <li
      className={cn(
        "flex items-start gap-2.5 px-3 py-2.5",
        s.state === "doing" && "bg-[rgb(var(--ink)/0.04)]",
        compact && "px-2 py-2",
      )}
    >
      <span
        className={cn(
          "mt-px flex size-[18px] shrink-0 items-center justify-center rounded-full text-[10px] font-semibold",
          STEP_DOT[s.state],
        )}
        aria-hidden
      >
        {s.state === "done" ? <Icon name="check" size={11} /> : s.n}
      </span>
      <span className="min-w-0 flex-1 leading-snug">
        <span
          className={cn(
            "block text-[13px] text-[var(--t1)]",
            s.state === "done" && "text-[var(--t4)] line-through decoration-[rgb(var(--ink)/0.3)]",
          )}
        >
          <span className="sr-only">Step {s.n}: </span>
          {s.text}
        </span>
        {s.state !== "done" && s.state !== "todo" ? (
          <span className={cn("mt-0.5 block text-[11px]", s.state === "blocked" ? "c-wait" : "c-green")}>
            {s.state === "doing" ? <i className="live-dot mr-1 inline-block" /> : null}
            {status}
          </span>
        ) : null}
      </span>
      {s.session ? (
        <button
          type="button"
          className="tag mono shrink-0"
          title={`Open ${s.session}`}
          onClick={() => navigate(`/s/${encodeURIComponent(s.session!)}`)}
        >
          {s.session}
        </button>
      ) : s.state === "todo" ? (
        <span className="mono shrink-0 text-[10.5px] text-[var(--t4)]">not started</span>
      ) : null}
    </li>
  );
}

/** The plan: title, progress and steps, with Paste and Edit. Shown when there is one, or in Autopilot. */
export function PlanPanel({ onError }: { onError: (m: string) => void }) {
  const { plan, loaded, set } = usePlan();
  const { info } = useAgentInfo();
  if (!loaded || (!plan && info?.mode !== "autopilot")) return null;
  return <PlanView plan={plan} set={set} onError={onError} />;
}

function PlanView({
  plan,
  set,
  onError,
  compact,
}: {
  plan: Plan | null;
  set: (p: Plan | null) => void;
  onError: (m: string) => void;
  compact?: boolean;
}) {
  const readOnly = useReadOnly();
  const [editing, setEditing] = useState<"paste" | "edit" | null>(null);
  const { done, total } = progress(plan);
  return (
    <section className={cn(compact ? "card overflow-hidden" : "border-b border-[var(--line)] pb-2")} aria-label="Plan">
      <div className="flex items-center gap-2 px-3 pt-3">
        <span className="label">Plan</span>
        <span className="flex-1" />
        {readOnly ? null : (
          <>
            <button type="button" className="btn sm ghost" onClick={() => setEditing("paste")}>
              <Icon name="paste" size={13} /> Paste
            </button>
            {plan ? (
              <button type="button" className="btn sm ghost" onClick={() => setEditing("edit")}>
                Edit
              </button>
            ) : null}
          </>
        )}
      </div>
      {plan ? (
        <>
          <div className="flex items-baseline gap-2 px-3 pt-1.5">
            <h3 className="trunc min-w-0 flex-1 text-[15px] font-semibold tracking-tight text-[var(--t1)]">
              {plan.title}
            </h3>
            <span className="mono shrink-0 text-[11px] text-[var(--t3)]">
              {done} / {total}
            </span>
          </div>
          <div className="flex gap-1 px-3 pt-2 pb-1" aria-hidden>
            {plan.steps.map((s) => (
              <i key={s.n} className={cn("h-[3px] flex-1 rounded-full", SEGMENT[s.state])} />
            ))}
          </div>
          <ol className="divide mt-1">
            {plan.steps.map((s) => (
              <StepRow key={s.n} s={s} compact={compact} />
            ))}
          </ol>
        </>
      ) : (
        <p className="sub px-3 pt-1.5 pb-2">
          No plan yet. Brine writes one when you give it work with several steps, or paste yours.
        </p>
      )}
      {editing ? (
        <PlanSheet plan={plan} mode={editing} onClose={() => setEditing(null)} onSaved={set} onError={onError} />
      ) : null}
    </section>
  );
}

function PlanSheet({
  plan,
  mode,
  onClose,
  onSaved,
  onError,
}: {
  plan: Plan | null;
  mode: "paste" | "edit";
  onClose: () => void;
  onSaved: (p: Plan | null) => void;
  onError: (m: string) => void;
}) {
  const [title, setTitle] = useState(mode === "edit" ? (plan?.title ?? "") : "");
  const [text, setText] = useState(mode === "edit" ? stepsText(plan) : "");
  const [busy, setBusy] = useState(false);
  const pasted = parsePaste(text);
  const name = title.trim() || pasted.title;
  const lines =
    mode === "paste"
      ? pasted.steps
      : text
          .split("\n")
          .map((l) => l.trim())
          .filter(Boolean);
  const save = () => {
    setBusy(true);
    const steps = mode === "paste" ? lines.map((t) => ({ text: t })) : editedSteps(plan, lines);
    api
      .setPlan(name, steps)
      .then((r) => {
        onSaved(r.plan);
        onClose();
      })
      .catch((e: Error) => onError(e.message))
      .finally(() => setBusy(false));
  };
  const clear = () => {
    setBusy(true);
    api
      .clearPlan()
      .then(() => {
        onSaved(null);
        onClose();
      })
      .catch((e: Error) => onError(e.message))
      .finally(() => setBusy(false));
  };
  return (
    <Sheet title={mode === "paste" ? "Paste a plan" : "Edit the plan"} onClose={onClose} wide>
      <div className="grid gap-4">
        <Field label="Title" hint={mode === "paste" && !title.trim() && pasted.title ? `“${pasted.title}”` : undefined}>
          <input
            className="field"
            value={title}
            maxLength={120}
            placeholder={mode === "paste" ? "From a # heading, or type one" : "Billing revamp"}
            onChange={(e) => setTitle(e.target.value)}
          />
        </Field>
        <Field
          label="Steps"
          hint={
            mode === "paste"
              ? "One step per line. Bullets and numbers are dropped."
              : "One step per line. Steps you keep keep their state."
          }
        >
          <textarea
            className="field min-h-[200px] font-mono text-[12.5px]"
            value={text}
            onChange={(e) => setText(e.target.value)}
            placeholder={"1. Map the billing routes\n2. Stripe webhook for invoice.paid\n3. Invoice PDF export"}
          />
        </Field>
        {mode === "paste" && plan ? <p className="sub">This replaces “{plan.title}”.</p> : null}
        <div className="flex flex-wrap gap-2">
          <button
            type="button"
            className="btn primary"
            disabled={busy || !name || lines.length === 0 || lines.length > 50}
            onClick={save}
          >
            {lines.length ? `Save ${plural(lines.length, "step")}` : "Save"}
          </button>
          <button type="button" className="btn ghost" onClick={onClose}>
            Cancel
          </button>
          {mode === "edit" ? (
            <button type="button" className="btn danger ml-auto" disabled={busy} onClick={clear}>
              Clear plan
            </button>
          ) : null}
        </div>
      </div>
    </Sheet>
  );
}

/**
 * Above Brine's chat: "While you were away" while Autopilot runs (or, in a
 * new conversation, the last 24 hours), and the plan where the side panel
 * is not shown.
 */
export function AutopilotSummary({ onError, idle }: { onError: (m: string) => void; idle?: boolean }) {
  const { digest, reload } = useDigest();
  const { plan, loaded, set } = usePlan();
  const { info } = useAgentInfo();
  const away = !!digest && (digest.running || (!!idle && digest.activity.length > 0));
  const showPlan = loaded && (!!plan || info?.mode === "autopilot");
  if (!away && !showPlan) return null;
  return (
    <div className="mx-auto flex w-full max-w-[760px] flex-col gap-3 px-4 pt-5 lg:px-6">
      {away ? <AwayCard digest={digest} reload={reload} onError={onError} /> : null}
      {showPlan ? (
        <div className="xl:hidden">
          <PlanView plan={plan} set={set} onError={onError} compact />
        </div>
      ) : null}
    </div>
  );
}

/** "While you were away": counts and what Brine did, with Undo on the latest automatic answer. */
function AwayCard({ digest, reload, onError }: { digest: Digest; reload: () => void; onError: (m: string) => void }) {
  const readOnly = useReadOnly();
  const [all, setAll] = useState(false);
  const [confirm, setConfirm] = useState<DigestEntry | null>(null);
  const [busy, setBusy] = useState<number | null>(null);
  const w = windowText(digest);
  const list = all ? digest.activity : digest.activity.slice(0, 6);
  const undo = (e: DigestEntry) => {
    setBusy(e.id);
    api
      .undo(e.id)
      .catch((err: Error) => onError(err.message))
      .finally(() => {
        setBusy(null);
        reload();
      });
  };
  const counts: [number, string, boolean?][] = [
    [digest.counts.answered, "prompts answered"],
    [digest.counts.finished, "sessions finished"],
    [digest.counts.published, "published"],
    [digest.counts.needs_you, "needs you", digest.counts.needs_you > 0],
  ];
  return (
    <section className="flex flex-col gap-3" aria-label={w.title}>
      <div className="glass p-4">
        <div className="flex items-baseline gap-2">
          <h3 className="text-[17px] font-medium tracking-tight text-[var(--t1)]">{w.title}</h3>
          <span className="mono ml-auto text-[11px] text-[var(--t4)]">{w.span}</span>
        </div>
        <div className="mt-3 grid grid-cols-2 gap-2 sm:grid-cols-4">
          {counts.map(([n, label, hot]) => (
            <div key={label} className="rounded-[var(--r-md)] bg-[rgb(var(--ink)/0.05)] px-3 py-2.5">
              <b className={cn("block text-[22px] leading-none font-medium text-[var(--t1)]", hot && "c-wait")}>{n}</b>
              <span className="mt-1.5 block text-[11.5px] text-[var(--t3)]">{label}</span>
            </div>
          ))}
        </div>
      </div>
      {digest.activity.length ? (
        <div>
          <div className="flex items-center px-1 pb-1.5">
            <span className="label">Activity</span>
            {digest.activity.length > 6 ? (
              <button type="button" className="link ml-auto text-[11.5px]" onClick={() => setAll(!all)}>
                {all ? "Show less" : `Show all ${digest.total}`}
              </button>
            ) : null}
          </div>
          <ul className="flex flex-col">
            {list.map((e) => {
              const t = activityText(e);
              return (
                <li key={e.id} className="flex items-baseline gap-3 px-1 py-1 text-[13px]">
                  <span
                    className="mono shrink-0 text-[11px] text-[var(--t4)]"
                    title={new Date(e.at).toLocaleString(locale)}
                  >
                    {clock(e.at)}
                  </span>
                  <span className="min-w-0 flex-1 break-words text-[var(--t2)]">
                    {t.text}
                    {t.detail ? <span className="text-[var(--t4)]"> · {t.detail}</span> : null}
                  </span>
                  {e.undo && !readOnly ? (
                    <button
                      type="button"
                      className="link shrink-0 text-[12px]"
                      disabled={busy === e.id}
                      onClick={() => setConfirm(e)}
                    >
                      Undo
                    </button>
                  ) : null}
                  {e.session_id && e.kind !== "plan" ? (
                    <button
                      type="button"
                      className="link shrink-0 text-[12px]"
                      onClick={() => navigate(`/s/${encodeURIComponent(e.target)}`)}
                    >
                      Open
                    </button>
                  ) : null}
                </li>
              );
            })}
          </ul>
        </div>
      ) : (
        <p className="sub px-1">Nothing yet. What Brine does while you are away shows here.</p>
      )}
      {confirm ? (
        <ConfirmSheet
          title={`Undo the answer in ${confirm.target}?`}
          body={UNDO_NOTE}
          action="Undo"
          danger
          onConfirm={() => undo(confirm)}
          onClose={() => setConfirm(null)}
        />
      ) : null}
    </section>
  );
}
