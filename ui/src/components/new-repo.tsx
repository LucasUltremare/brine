import { useEffect, useState } from "react";
import { useAccounts } from "../lib/accounts";
import { api, type GitHubRepo } from "../lib/api";
import { githubAccounts, githubLabel } from "../lib/github";
import { repoNameFrom, validRepoName } from "../lib/new-repo";
import { Icon } from "./icons";
import { Field } from "./sheet";

/**
 * Creates a repository on GitHub, which becomes a project. Not a <form>: it is
 * also shown inside one (New session, the first run).
 */
export function NewRepo({
  initialAccount,
  onCreated,
  onCancel,
}: {
  /** The GitHub account to start with (the default one when left out). */
  initialAccount?: string | null;
  onCreated: (repo: GitHubRepo) => void;
  onCancel?: () => void;
}) {
  const accounts = githubAccounts(useAccounts());
  const [chosen, setChosen] = useState<string | null>(initialAccount ?? null);
  const account = accounts.find((a) => a.id === chosen) ?? accounts.find((a) => a.default);
  const id = account?.id;
  const [owners, setOwners] = useState<string[] | null>(null);
  const [owner, setOwner] = useState("");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [isPrivate, setPrivate] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Who it can belong to: the account, then its organizations. Without an
  // answer it is the account's own.
  useEffect(() => {
    setOwners(null);
    setOwner("");
    if (!id) return;
    let on = true;
    api
      .githubOwners(id)
      .then((r) => on && setOwners(r.owners))
      .catch((e: Error) => on && setError(e.message));
    return () => {
      on = false;
    };
  }, [id]);

  const ready = !!id && validRepoName(name) && !busy;
  const create = () => {
    if (!ready) return;
    setBusy(true);
    setError(null);
    api
      .createRepo({ name, owner, account: id, private: isPrivate, description: description.trim() })
      .then((r) => onCreated(r.repo))
      .catch((e: Error) => {
        setError(e.message);
        setBusy(false);
      });
  };
  // Enter creates the repository, and never submits a form around this one.
  const onEnter = (e: React.KeyboardEvent) => {
    if (e.key !== "Enter" || e.nativeEvent.isComposing) return;
    e.preventDefault();
    create();
  };

  return (
    <fieldset disabled={busy} className="min-w-0 space-y-4" aria-label="New GitHub repository">
      {accounts.length > 1 ? (
        <Field label="GitHub account">
          <select
            className="field"
            value={id ?? ""}
            onChange={(e) => {
              setError(null);
              setChosen(e.target.value);
            }}
          >
            {accounts.map((a) => (
              <option key={a.id} value={a.id}>
                {githubLabel(a)}
              </option>
            ))}
          </select>
        </Field>
      ) : null}
      <Field label="Owner">
        <select className="field" value={owner} disabled={!owners} onChange={(e) => setOwner(e.target.value)}>
          {owners ? (
            owners.map((o, i) => (
              <option key={o} value={i === 0 ? "" : o}>
                {o}
              </option>
            ))
          ) : (
            <option value="">{account ? githubLabel(account) : ""}</option>
          )}
        </select>
      </Field>
      <Field label="Repository name">
        <input
          className="field mono"
          value={name}
          onChange={(e) => setName(repoNameFrom(e.target.value))}
          onKeyDown={onEnter}
          placeholder="my-app"
          autoCapitalize="none"
          autoCorrect="off"
          spellCheck={false}
        />
      </Field>
      <Field label="Description (optional)">
        <input
          className="field"
          value={description}
          maxLength={350}
          onChange={(e) => setDescription(e.target.value)}
          onKeyDown={onEnter}
        />
      </Field>
      <div>
        <div className="seg" role="group" aria-label="Who can see it">
          <button type="button" aria-pressed={isPrivate} onClick={() => setPrivate(true)}>
            Private
          </button>
          <button type="button" aria-pressed={!isPrivate} onClick={() => setPrivate(false)}>
            Public
          </button>
        </div>
        <p className="sub mt-1.5">
          {isPrivate ? "Only people with access on GitHub can see it." : "Anyone on the internet can see it."}
        </p>
      </div>
      {error ? (
        <div className="note bad" role="alert">
          <Icon name="warn" size={15} />
          <span>{error}</span>
        </div>
      ) : null}
      <div className="flex gap-2">
        {onCancel ? (
          <button type="button" className="btn" onClick={onCancel}>
            Cancel
          </button>
        ) : null}
        <button type="button" className="btn primary flex-1" disabled={!ready} onClick={create}>
          {busy ? "Creating the repository…" : "Create repository"}
        </button>
      </div>
    </fieldset>
  );
}
