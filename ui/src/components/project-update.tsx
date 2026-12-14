import { useCallback, useEffect, useState } from "react";
import { api, type WatchProject } from "../lib/api";
import { useFeedEvent } from "../lib/feed";
import { useReadOnly } from "../lib/me";
import { plural, type Project } from "../lib/sessions";
import { Icon } from "./icons";

/** Says whether a project's folder has the latest code, and gets it. */
export function ProjectUpdate({ project: p }: { project: Project }) {
  const readOnly = useReadOnly();
  const [seen, setSeen] = useState<WatchProject | null>(null);
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const load = useCallback(() => {
    api
      .watch()
      .then((s) => setSeen(s.projects.find((x) => x.project_id === p.id) ?? null))
      .catch(() => {});
  }, [p.id]);
  useEffect(() => load(), [load]);
  useFeedEvent("repo.updated", load);

  const update = () => {
    setBusy(true);
    setDone(null);
    setError(null);
    api
      .updateProject(p.id)
      .then((u) => {
        setDone(
          u.commits
            ? `Got ${plural(u.commits, "new commit")} on ${u.branch}. New sessions start from it.`
            : `Up to date (${u.branch}).`,
        );
        load();
      })
      .catch((e: Error) => setError(e.message))
      .finally(() => setBusy(false));
  };

  const behind = !!seen?.behind && !done;
  return (
    <div className="card flex items-center gap-3 p-3.5" role="status">
      <Icon name="branch" size={16} className={behind ? "c-wait" : "text-[var(--t3)]"} />
      <div className="min-w-0 flex-1">
        <p className="h3 text-[13.5px]">{behind ? "There is new code on the remote" : "Project code"}</p>
        {error ? (
          <p className="mt-0.5 text-[12.5px] break-words text-[var(--wait)]">{error}</p>
        ) : (
          <p className="sub mt-0.5">
            {busy
              ? "Getting new commits…"
              : (done ?? "New sessions start from the copy on the computer running Brine. Running ones keep theirs.")}
          </p>
        )}
      </div>
      <button type="button" className={behind ? "btn primary" : "btn"} disabled={busy || readOnly} onClick={update}>
        <Icon name="refresh" size={14} /> {busy ? "Updating…" : "Update"}
      </button>
    </div>
  );
}
