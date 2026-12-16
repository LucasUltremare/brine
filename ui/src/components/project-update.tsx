import { useCallback, useEffect, useState } from "react";
import { api, ApiError, type Diverged, type WatchProject } from "../lib/api";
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
  const [own, setOwn] = useState<Diverged | null>(null);
  const load = useCallback(() => {
    api
      .watch()
      .then((s) => setSeen(s.projects.find((x) => x.project_id === p.id) ?? null))
      .catch(() => {});
  }, [p.id]);
  useEffect(() => load(), [load]);
  useFeedEvent("repo.updated", load);

  const update = (how?: "merge" | "remote") => {
    setBusy(true);
    setDone(null);
    setError(null);
    api
      .updateProject(p.id, how)
      .then((u) => {
        setOwn(null);
        setDone(
          [
            u.commits
              ? `Got ${plural(u.commits, "new commit")} on ${u.branch}. New sessions start from it.`
              : `Up to date (${u.branch}).`,
            u.merged ? "Your own commits are in it too, and still only on this computer." : "",
            u.backup ? `The folder as it was: branch ${u.backup}.` : "",
          ]
            .filter(Boolean)
            .join(" "),
        );
        load();
      })
      .catch((e: Error) => {
        const d = e instanceof ApiError ? (e.body as { diverged?: Diverged } | undefined)?.diverged : undefined;
        setOwn(d ?? null);
        setError(d ? null : e.message);
      })
      .finally(() => setBusy(false));
  };

  const behind = !!seen?.behind && !done;
  if (own) {
    const stuck = !!own.conflicts?.length;
    return (
      <div className="card p-4" role="status">
        <div className="flex items-start gap-3">
          <Icon name="branch" size={16} className="c-wait mt-0.5" />
          <div className="min-w-0 flex-1">
            <p className="h3 text-[13.5px]">
              {stuck ? "The two versions touch the same lines" : "This project has commits that were never pushed"}
            </p>
            <p className="sub mt-0.5">
              {stuck
                ? "Brine could not combine them by itself. Nothing was changed. These files differ:"
                : `${plural(own.own, "commit")} on ${own.branch} only in its folder, and ${plural(own.remote, "new commit")} on the remote. Only in the folder:`}
            </p>
            <ul className="mt-2 max-h-40 space-y-0.5 overflow-y-auto font-mono text-[12px] text-[var(--t2)]">
              {stuck
                ? own.conflicts!.map((f) => (
                    <li key={f} className="break-all">
                      {f}
                    </li>
                  ))
                : own.commits.map((c) => (
                    <li key={c.id} className="trunc" title={c.subject}>
                      <span className="text-[var(--t3)]">{c.id}</span> {c.subject}
                    </li>
                  ))}
              {!stuck && own.own > own.commits.length ? <li>and {own.own - own.commits.length} more</li> : null}
            </ul>
            <p className="sub mt-2">
              A backup branch in the project always keeps your commits. Nothing is sent to the remote.
            </p>
            <div className="mt-3 flex flex-wrap gap-2">
              {stuck ? null : (
                <button
                  type="button"
                  className="btn primary"
                  disabled={busy || readOnly}
                  onClick={() => update("merge")}
                >
                  {busy ? "Working…" : "Keep both"}
                </button>
              )}
              <button type="button" className="btn" disabled={busy || readOnly} onClick={() => update("remote")}>
                Use the remote&apos;s
              </button>
              <button type="button" className="btn ghost" disabled={busy} onClick={() => setOwn(null)}>
                Not now
              </button>
            </div>
          </div>
        </div>
      </div>
    );
  }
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
              : (done ??
                "New sessions start from the remote's latest code, or from the folder when it is on another branch or has commits of its own. Running ones keep theirs.")}
          </p>
        )}
      </div>
      <button
        type="button"
        className={behind ? "btn primary" : "btn"}
        disabled={busy || readOnly}
        onClick={() => update()}
      >
        <Icon name="refresh" size={14} /> {busy ? "Updating…" : "Update"}
      </button>
    </div>
  );
}
