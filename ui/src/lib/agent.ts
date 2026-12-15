// Approvals and the agent's settings, kept fresh by the event feed.
import { useCallback, useEffect, useState } from "react";
import { api, type AgentInfo, type Approval, type AuditEntry, type Digest, type Plan } from "./api";
import { useFeed, useFeedEvent } from "./feed";

export function usePendingApprovals(): { list: Approval[]; reload: () => void } {
  const [list, setList] = useState<Approval[]>([]);
  const reload = useCallback(() => {
    api
      .approvals("pending")
      .then(setList)
      .catch(() => {});
  }, []);
  // (re)load whenever the feed (re)connects: events may have been missed
  const { connected } = useFeed();
  useEffect(() => {
    if (connected) reload();
  }, [connected, reload]);
  useFeedEvent("approval.requested", reload);
  useFeedEvent("approval.decided", reload);
  return { list, reload };
}

export function useAgentInfo(): { info: AgentInfo | null; set: (i: AgentInfo) => void } {
  const [info, set] = useState<AgentInfo | null>(null);
  const load = useCallback(() => {
    api
      .agent()
      .then(set)
      .catch(() => {});
  }, []);
  useEffect(load, [load]);
  useFeedEvent("approval.requested", load);
  useFeedEvent("approval.decided", load);
  // The mode changed on another device.
  useFeedEvent(
    "audit.added",
    useCallback(
      (d: unknown) => {
        if ((d as AuditEntry).action === "set_autonomy") load();
      },
      [load],
    ),
  );
  return { info, set };
}

/** The plan Autopilot follows (null: none), kept fresh by the feed. */
export function usePlan(): { plan: Plan | null; loaded: boolean; set: (p: Plan | null) => void } {
  const [plan, set] = useState<Plan | null>(null);
  const [loaded, setLoaded] = useState(false);
  const load = useCallback(() => {
    api
      .plan()
      .then((r) => {
        set(r.plan);
        setLoaded(true);
      })
      .catch(() => {});
  }, []);
  const { connected } = useFeed();
  useEffect(() => {
    if (connected) load();
  }, [connected, load]);
  useFeedEvent("plan.updated", load);
  return { plan, loaded, set };
}

/** "While you were away": reloaded when something is audited. */
export function useDigest(): { digest: Digest | null; reload: () => void } {
  const [digest, set] = useState<Digest | null>(null);
  const reload = useCallback(() => {
    api
      .digest()
      .then(set)
      .catch(() => {});
  }, []);
  const { connected } = useFeed();
  useEffect(() => {
    if (connected) reload();
  }, [connected, reload]);
  useFeedEvent("audit.added", reload);
  useFeedEvent("approval.requested", reload);
  useFeedEvent("approval.decided", reload);
  return { digest, reload };
}

/** Human words for an audit or approval action. */
export const ACTION_LABEL: Record<string, string> = {
  add_project: "Add project",
  create_session: "Start session",
  send_input: "Type into session",
  give_file: "Give a file to session",
  stop_session: "Stop session",
  trash_session: "Trash session",
  publish_branch: "Publish branch",
  host_exec: "Run on this computer",
  approve: "Approved",
  deny: "Denied",
  set_autonomy: "Autonomy changed",
  set_default_push: "Default-branch pushes",
  set_project_rule: "Project rule",
  take_over: "Took over",
  hand_back: "Handed back",
  rotate_mcp_token: "New MCP token",
  set_plan: "Replace plan",
  update_step: "Mark plan step",
  queue_task: "Queue task",
  approve_task: "Approve task",
  ask_task_changes: "Ask for changes",
  discard_task: "Discard task",
  set_task_push: "Task publishing",
  clear_plan: "Clear plan",
  undo: "Undo answer",
};

/**
 * Where SSH reaches this Brine: its account at the address this page came
 * from. Undefined when that address is this computer itself (a tunnel or
 * localhost tells nothing about SSH).
 */
export function sshTarget(user: string | undefined, host: string, tunnel?: string): string | undefined {
  host = host.replace(/^\[|\]$/g, "");
  if (!user || !host || host === tunnel || /^(localhost|127\.[\d.]+|::1)$/i.test(host) || host.endsWith(".localhost")) {
    return undefined;
  }
  return `${/^[\w.-]+$/.test(user) ? user : "you"}@${host}`;
}

/** The line that lets a CLI on another computer drive this Brine, over SSH. */
export function mcpOverSSH(cli: "claude" | "codex" | "gemini", program = "brine", target = "you@server"): string {
  const run = `ssh ${target} ${program} mcp stdio`;
  return cli === "codex" ? `codex mcp add brine -- ${run}` : `${cli} mcp add --scope user brine ${run}`;
}
