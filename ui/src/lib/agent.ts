// Approvals and the agent's settings, kept fresh by the event feed.
import { useCallback, useEffect, useState } from "react";
import { api, type AgentInfo, type Approval } from "./api";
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
  return { info, set };
}

/** Human words for an audit or approval action. */
export const ACTION_LABEL: Record<string, string> = {
  create_session: "Start session",
  send_input: "Type into session",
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
};
