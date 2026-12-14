// Autopilot: the plan, the "While you were away" digest and Undo. Pure helpers.
import type { Digest, DigestEntry, Plan, PlanStep, StepIn } from "./api";
import { t } from "./i18n";

export const PLAN_STEPS_MAX = 50;
export const STEP_TEXT_MAX = 300;
export const TITLE_MAX = 120;

const BULLET = /^\s*(?:[-*+•]\s+|\d{1,3}[.)]\s+|\[[ xX]\]\s+)/;

/** Pasted text → a plan: one step per line, bullets and numbers dropped. A first "# Heading" is the title. */
export function parsePaste(text: string): { title: string; steps: string[] } {
  let title = "";
  const steps: string[] = [];
  for (const raw of text.split(/\r?\n/)) {
    let line = raw.trim();
    if (!line) continue;
    const h = /^#{1,6}\s+(.*)$/.exec(line);
    if (h) {
      if (!title && steps.length === 0) title = h[1]!.trim().slice(0, TITLE_MAX);
      continue;
    }
    while (BULLET.test(line)) line = line.replace(BULLET, "");
    line = line.trim();
    if (line) steps.push(line.slice(0, STEP_TEXT_MAX));
  }
  return { title, steps: steps.slice(0, PLAN_STEPS_MAX) };
}

/** The plan's steps as an editable text, one per line. */
export function stepsText(plan: Plan | null): string {
  return plan ? plan.steps.map((s) => s.text).join("\n") : "";
}

/**
 * Edited lines → steps for PUT /api/v1/plan. A line that is still the text
 * of a step keeps that step (its state, session and the time it got its state).
 */
export function editedSteps(plan: Plan | null, lines: string[]): StepIn[] {
  const unused = new Map<string, PlanStep[]>();
  for (const s of plan?.steps ?? []) unused.set(s.text, [...(unused.get(s.text) ?? []), s]);
  return lines.map((text) => {
    const old = unused.get(text)?.shift();
    return old ? { text, session: old.session, was: old.n } : { text };
  });
}

export function progress(plan: Plan | null): { done: number; total: number } {
  const steps = plan?.steps ?? [];
  return { done: steps.filter((s) => s.state === "done").length, total: steps.length };
}

/** "8 h 32 m", "12 m", "under a minute". */
export function duration(ms: number): string {
  const m = Math.floor(Math.max(0, ms) / 60_000);
  if (m < 1) return "under a minute";
  if (m < 60) return `${m} m`;
  const h = Math.floor(m / 60);
  if (h < 48) return m % 60 ? `${h} h ${m % 60} m` : `${h} h`;
  return `${Math.floor(h / 24)} days`;
}

/** What a step's state reads as in the plan. */
export function stepStatus(s: PlanStep, now = Date.now()): string {
  switch (s.state) {
    case "doing":
      return `in progress · ${duration(now - Date.parse(s.updated_at))}`;
    case "blocked":
      return s.note ? `Needs you: ${s.note}` : "Needs you";
    case "done":
      return t("done");
    default:
      return t("not started");
  }
}

/** The digest's heading and window. */
export function windowText(d: Digest, now = Date.now()): { title: string; span: string } {
  if (d.running) return { title: "While you were away", span: `running ${duration(now - Date.parse(d.since))}` };
  return { title: "Last 24 hours", span: d.last_run?.until ? `Autopilot ran ${durationOf(d.last_run)}` : "" };
}

function durationOf(r: { since: string; until?: string }): string {
  return duration(Date.parse(r.until ?? "") - Date.parse(r.since));
}

/** "07:38". */
export function clock(iso: string): string {
  const d = new Date(iso);
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

const failed = (e: DigestEntry) => /failed|refused/.test(e.outcome);

/** One activity line, in words: the lead and the quieter detail after it. Plain text, never HTML. */
export function activityText(e: DigestEntry): { text: string; detail: string } {
  const by = e.actor.startsWith("user") ? t("you") : "";
  const parts: string[] = [];
  let text: string;
  switch (e.kind) {
    case "answer":
      text = `Answered ${e.target}: ${e.answer || "Enter"}`;
      if (e.prompt) parts.push(e.prompt);
      break;
    case "start":
      text = `Started a session in ${e.target}`;
      break;
    case "stop":
      text = e.action === "trash_session" ? `Moved ${e.target} to the trash` : `Stopped ${e.target}`;
      break;
    case "publish":
      text = `Published ${e.target}`;
      break;
    case "plan":
      text =
        e.action === "set_plan"
          ? "Replaced the plan"
          : e.action === "clear_plan"
            ? "Cleared the plan"
            : `Marked step ${e.step ?? "?"}${e.detail ? `: ${e.detail}` : ""}`;
      break;
    case "undo":
      text = `Undid the answer in ${e.target}`;
      break;
    default:
      text = `${e.action} ${e.target}`.trim();
  }
  if (e.step && e.kind !== "plan") parts.push(`plan step ${e.step}`);
  if (by) parts.push(`by ${by}`);
  if (failed(e)) parts.push(t("failed"));
  if (e.undone) parts.push(t("undone"));
  return { text, detail: parts.join(" · ") };
}

/** What Undo does, said before it is done. */
export const UNDO_NOTE =
  "Puts the session's files back as they were before this answer, and interrupts its CLI. Commands that already ran (installs, migrations, pushes) are not undone.";
