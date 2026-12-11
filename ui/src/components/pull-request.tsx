import { useEffect, useState, type FormEvent } from "react";
import { api } from "../lib/api";
import { isPRUrl, prLabel, prTitleProblem } from "../lib/pr";
import type { Session } from "../lib/sessions";
import { Icon } from "./icons";
import { Field, Sheet } from "./sheet";

/** Where a session's pull request is. */
export function PRLink({ url }: { url: string }) {
  if (!isPRUrl(url)) return null;
  return (
    <a className="link" href={url} target="_blank" rel="noreferrer noopener" title={url}>
      PR {prLabel(url)}
    </a>
  );
}

/** The pull request a session already opened ("" while none). */
export function usePullRequest(s: Session): [string, (url: string) => void] {
  const [url, setUrl] = useState("");
  useEffect(() => {
    let live = true;
    api.pullRequest(s.id).then(
      (r) => live && setUrl(r.url),
      () => {},
    );
    return () => {
      live = false;
    };
  }, [s.id]);
  return [url, setUrl];
}

/** Edit the title and body, then push the branch and open the pull request. */
export function PullRequestSheet({
  session,
  onClose,
  onOpened,
}: {
  session: Session;
  onClose: () => void;
  onOpened: (url: string) => void;
}) {
  const [title, setTitle] = useState("");
  const [body, setBody] = useState("");
  const [draft, setDraft] = useState(false);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [done, setDone] = useState("");

  useEffect(() => {
    let live = true;
    api
      .pullRequest(session.id, true)
      .then((r) => {
        if (!live) return;
        setTitle((t) => t || r.title || "");
        setBody((b) => b || r.body || "");
        setDone(r.url);
      })
      .catch(() => {})
      .finally(() => live && setLoading(false));
    return () => {
      live = false;
    };
  }, [session.id]);

  const problem = prTitleProblem(title);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (problem || busy) return;
    setBusy(true);
    setError(null);
    api
      .openPullRequest(session.id, { title: title.trim(), body, draft })
      .then((r) => {
        setDone(r.url);
        onOpened(r.url);
      })
      .catch((err: Error) => setError(err.message))
      .finally(() => setBusy(false));
  };

  return (
    <Sheet title="Open pull request" onClose={onClose} wide>
      {done && isPRUrl(done) ? (
        <div className="space-y-4">
          <div className="note">
            <Icon name="check" size={15} />
            <span>
              Pull request opened: <PRLink url={done} />
            </span>
          </div>
          <div className="flex justify-end">
            <button type="button" className="btn primary" onClick={onClose}>
              Done
            </button>
          </div>
        </div>
      ) : (
        <form onSubmit={submit} className="space-y-4">
          <fieldset disabled={busy || loading} className="min-w-0 space-y-4">
            <p className="sub">
              Pushes <b>{session.branch}</b> to GitHub, then opens a pull request for it.
            </p>
            <Field label="Title">
              <input
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                maxLength={256}
                placeholder={loading ? "Reading the commits…" : "What does this change?"}
                autoCapitalize="sentences"
                className="w-full"
              />
            </Field>
            <Field label="Description">
              <textarea
                value={body}
                onChange={(e) => setBody(e.target.value)}
                rows={8}
                maxLength={20000}
                className="w-full"
              />
            </Field>
            <label className="flex items-center gap-2 text-[13px] text-[var(--t2)]">
              <input type="checkbox" checked={draft} onChange={(e) => setDraft(e.target.checked)} />
              Open as a draft
            </label>
          </fieldset>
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
            <button type="submit" className="btn primary" disabled={!!problem || busy || loading} title={problem ?? ""}>
              {busy ? "Opening…" : "Open pull request"}
            </button>
          </div>
        </form>
      )}
    </Sheet>
  );
}
