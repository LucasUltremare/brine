import { cn } from "../brand";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useAccounts } from "../lib/accounts";
import { api, type GitHubRepo } from "../lib/api";
import { githubAccounts, githubLabel } from "../lib/github";
import { ago } from "../lib/sessions";
import { Icon } from "./icons";
import { NewRepo } from "./new-repo";
import { Sheet } from "./sheet";

/** The repositories a GitHub account can reach (null: not known yet which), fetched once per account. */
export function useGitHubRepos(account: string | null) {
  const [repos, setRepos] = useState<GitHubRepo[] | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  // Answers for an account that is no longer the one shown are dropped.
  const asked = useRef(0);
  const load = useCallback(
    (refresh = false) => {
      if (!account) return;
      const n = ++asked.current;
      const now = () => n === asked.current;
      setLoading(true);
      setError(null);
      api
        .githubRepos(account, refresh)
        .then((r) => now() && setRepos(r.repos))
        .catch((e: Error) => now() && setError(e.message))
        .finally(() => now() && setLoading(false));
    },
    [account],
  );
  useEffect(() => {
    setRepos(null);
    load();
  }, [load]);
  return { repos, error, loading, reload: () => load(true), refetch: () => load() };
}

/** Matches a repository against what was typed: every word, in its name or description. */
export function repoMatches(r: GitHubRepo, q: string): boolean {
  const hay = `${r.full_name} ${r.description ?? ""}`.toLowerCase();
  return q
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((w) => hay.includes(w));
}

/** A searchable list of the user's GitHub repositories; one can be selected. */
export function GitHubRepoPicker({
  selected,
  onSelect,
}: {
  selected?: string | null;
  onSelect?: (r: GitHubRepo) => void;
}) {
  const accounts = githubAccounts(useAccounts());
  const [chosen, setChosen] = useState<string | null>(null);
  const account = (accounts.find((a) => a.id === chosen) ?? accounts.find((a) => a.default))?.id ?? null;
  const { repos, error, loading, reload, refetch } = useGitHubRepos(account);
  const [creating, setCreating] = useState(false);
  const [q, setQ] = useState("");
  const shown = useMemo(() => (repos ?? []).filter((r) => !r.archived && repoMatches(r, q)), [repos, q]);

  const which =
    accounts.length > 1 ? (
      <select
        className="field"
        aria-label="GitHub account"
        value={account ?? ""}
        onChange={(e) => setChosen(e.target.value)}
      >
        {accounts.map((a) => (
          <option key={a.id} value={a.id}>
            {githubLabel(a)}
          </option>
        ))}
      </select>
    ) : null;

  if (creating && onSelect)
    return (
      <NewRepo
        initialAccount={account}
        onCancel={() => {
          setCreating(false);
          refetch(); // one that was created but not cloned is in the list
        }}
        onCreated={(r) => {
          setCreating(false);
          setQ("");
          if (r.account) setChosen(r.account);
          refetch();
          onSelect(r);
        }}
      />
    );

  if (error)
    return (
      <div className="space-y-3">
        {which}
        <div className="note bad">
          <Icon name="warn" size={15} />
          <span>{error}</span>
        </div>
        <button type="button" className="btn sm" onClick={reload}>
          Try again
        </button>
      </div>
    );

  return (
    <div className="space-y-2">
      {which}
      <div className="flex items-center gap-1.5">
        <label className="relative min-w-0 flex-1">
          <span className="pointer-events-none absolute top-1/2 left-2.5 -translate-y-1/2 text-[var(--t4)]">
            <Icon name="search" size={14} />
          </span>
          <input
            className="field pl-8"
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder={repos ? `Search ${repos.length} repositories` : "Search repositories"}
            aria-label="Search repositories"
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
          />
        </label>
        <button
          type="button"
          className="icon-btn"
          aria-label="Refresh"
          title="Refresh"
          disabled={loading}
          onClick={reload}
        >
          <Icon name="refresh" size={15} />
        </button>
        {onSelect ? (
          <button type="button" className="btn sm" onClick={() => setCreating(true)}>
            <Icon name="plus" size={14} /> New repository
          </button>
        ) : null}
      </div>
      <div
        className="scroll max-h-[320px] overflow-y-auto rounded-[var(--r-md)] border border-[var(--line)]"
        role="listbox"
        aria-label="GitHub repositories"
        aria-busy={loading}
      >
        {loading && !repos ? (
          <p className="sub px-3 py-6 text-center">Loading your repositories from GitHub…</p>
        ) : shown.length === 0 ? (
          <p className="sub px-3 py-6 text-center">{q ? "No repository matches." : "No repositories."}</p>
        ) : (
          shown.map((r) => {
            const on = selected === r.full_name;
            return (
              <button
                key={r.full_name}
                type="button"
                role="option"
                aria-selected={on}
                disabled={!onSelect}
                onClick={() => onSelect?.(r)}
                className={cn(
                  "flex w-full items-start gap-2.5 border-b border-[var(--line)] px-3 py-2.5 text-left last:border-b-0",
                  onSelect && "hover:bg-[rgb(var(--ink)/0.04)]",
                  on && "bg-[rgb(var(--ink)/0.08)]",
                )}
              >
                <span className="mt-0.5 shrink-0 text-[var(--t3)]">
                  <Icon name={r.private ? "lock" : "repo"} size={14} />
                </span>
                <span className="min-w-0 flex-1">
                  <span className="flex items-center gap-2">
                    <span className="mono trunc text-[12.5px] text-[var(--t1)]">{r.full_name}</span>
                    {r.project ? <span className="chip sm">project</span> : null}
                    {r.fork ? <span className="chip sm">fork</span> : null}
                  </span>
                  {r.description ? <span className="sub trunc mt-0.5 block">{r.description}</span> : null}
                </span>
                {r.pushed_at ? (
                  <span className="sub shrink-0 text-[11px] whitespace-nowrap">{ago(r.pushed_at)}</span>
                ) : null}
                {on ? (
                  <span className="shrink-0 text-[var(--t1)]">
                    <Icon name="check" size={14} />
                  </span>
                ) : null}
              </button>
            );
          })
        )}
      </div>
    </div>
  );
}

/** Settings → Accounts → GitHub → Repositories: what sessions can be started on. */
export function GitHubReposSheet({
  onClose,
  onStart,
}: {
  onClose: () => void;
  /** Start a session on the repository (the New session sheet takes over). */
  onStart: (repo: GitHubRepo) => void;
}) {
  const [pick, setPick] = useState<GitHubRepo | null>(null);
  return (
    <Sheet title="GitHub repositories" onClose={onClose} wide>
      <div className="space-y-4">
        <p className="sub">
          The repositories your GitHub sign-in can clone. Pick one to start a session on it: Brine clones it once on
          this computer and keeps it as a project.
        </p>
        <GitHubRepoPicker selected={pick?.full_name} onSelect={setPick} />
        <button type="button" className="btn primary lg wide" disabled={!pick} onClick={() => pick && onStart(pick)}>
          {pick ? `Start a session on ${pick.full_name}` : "Pick a repository"}
        </button>
      </div>
    </Sheet>
  );
}
