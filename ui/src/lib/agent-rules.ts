// Per-project rules for the Brine agent (enforced by the server, gate.go).
import type { AgentInfo, ProjectAccess, ProjectRule } from "./api";
import { t } from "./i18n";
import type { SessionMap } from "./sessions";

export const DEFAULT_RULE: ProjectRule = { sessions: "allow", max_running: 0 };
/** Same bound as the server's MaxRunningLimit. */
export const MAX_RUNNING_LIMIT = 50;

export const ACCESS: { id: ProjectAccess; label: string; hint: string }[] = [
  { id: "allow", label: "Allowed", hint: "Starts sessions here as the autonomy mode allows" },
  { id: "ask", label: "Ask first", hint: "Always asks before starting a session here, even on Autopilot" },
  { id: "never", label: "Never", hint: "Never starts sessions here" },
];

/** The rule for a project; projects missing from info use the default. */
export function ruleFor(info: AgentInfo | null, projectId: string): ProjectRule {
  return info?.rules?.[projectId] ?? DEFAULT_RULE;
}

/** The limit after pressing − or +, kept within 0 (no limit) and the server's bound. */
export function stepLimit(n: number, delta: number): number {
  return Math.min(MAX_RUNNING_LIMIT, Math.max(0, Math.round(n) + delta));
}

/** Active sessions Brine started in a project (what the limit counts). */
export function brineRunning(sessions: SessionMap, projectId: string): number {
  let n = 0;
  for (const s of sessions.values()) {
    if (
      s.project_id === projectId &&
      s.created_by === "orchestrator" &&
      (s.status === "creating" || s.status === "running" || s.status === "paused")
    )
      n++;
  }
  return n;
}

/** One short line for a project's row. */
export function ruleSummary(rule: ProjectRule, running: number): string {
  if (rule.sessions === "never") return "not allowed";
  const ask = rule.sessions === "ask" ? "asks first" : "";
  const cap = rule.max_running > 0 ? `${running} of ${rule.max_running} running` : running ? `${running} running` : "";
  return [ask, cap].filter(Boolean).join(" · ") || t("allowed");
}
