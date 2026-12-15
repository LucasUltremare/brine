import { useCallback, useEffect, useState, type CSSProperties } from "react";
import { api, type TrashSettings, type Usage } from "../lib/api";
import { useFeed } from "../lib/feed";
import { navigate, type Route } from "../lib/router";
import { ago, CLI_LABEL, deletesIn, formatBytes, plural, type Session } from "../lib/sessions";
import { CliCube } from "../components/cli-cube";
import { ConfirmSheet } from "../components/dialogs";
import { Icon } from "../components/icons";
import { AppShell, PageTitle } from "../components/shell";

export function TrashPage({ route, onError }: { route: Route; onError: (m: string) => void }) {
  const { sessions } = useFeed();
  const [items, setItems] = useState<Session[] | null>(null);
  const [usage, setUsage] = useState<Usage | null>(null);
  const [settings, setSettings] = useState<TrashSettings | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [confirm, setConfirm] = useState<"empty" | Session | null>(null);

  const load = useCallback(() => {
    api
      .trash()
      .then(setItems)
      .catch((e: Error) => onError(e.message));
    api
      .storage()
      .then(setUsage)
      .catch(() => {});
    api
      .settings()
      .then((s) => setSettings(s.trash))
      .catch(() => {});
  }, [onError]);
  const n = sessions.size;
  useEffect(() => load(), [load, n]);

  const restore = (s: Session) => {
    setBusy(s.id);
    api
      .restore(s.id)
      .then(() => navigate(`/s/${encodeURIComponent(s.name)}`))
      .catch((e: Error) => onError(e.message))
      .finally(() => {
        setBusy(null);
        load();
      });
  };
  const purge = (s: Session) =>
    api
      .remove(s.id, "purge")
      .catch((e: Error) => onError(e.message))
      .finally(load);
  const empty = () =>
    api
      .emptyTrash()
      .catch((e: Error) => onError(e.message))
      .finally(load);

  const total = items?.reduce((sum, s) => sum + (usage?.sessions[s.id] ?? 0), 0) ?? 0;

  return (
    <AppShell
      route={route}
      onError={onError}
      title={
        <PageTitle sub={items ? `${plural(items.length, "session")} · ${formatBytes(total)}` : undefined}>
          Trash
        </PageTitle>
      }
      actions={
        items?.length ? (
          <button type="button" className="btn danger" onClick={() => setConfirm("empty")}>
            <Icon name="trash" size={14} /> Empty trash
          </button>
        ) : null
      }
    >
      <div className="view-in mx-auto max-w-3xl">
        <p className="sub mb-4 text-[12.5px]">
          {settings?.enabled === false
            ? "The trash is off: deleted sessions go away at once. Turn it on in Settings → Storage."
            : settings?.days
              ? `Deleted sessions keep their workspace and branch here for ${settings.days} days, then go away for good.`
              : "Deleted sessions keep their workspace and branch here until you empty the trash."}{" "}
          <button type="button" className="link" onClick={() => navigate("/settings/storage")}>
            Change
          </button>
          {items?.length ? (
            <>
              {" "}
              · Need space now?{" "}
              <button type="button" className="link" onClick={() => navigate("/settings/storage")}>
                Open Clean up
              </button>
            </>
          ) : null}
        </p>
        {items === null ? (
          <div className="card skeleton h-40" />
        ) : items.length === 0 ? (
          <section className="mt-16 text-center">
            <div className="tile mx-auto">
              <Icon name="trash" size={20} />
            </div>
            <h2 className="h2 mt-4">The trash is empty</h2>
            <p className="sub mt-1">Sessions you delete land here first, so you can bring them back.</p>
          </section>
        ) : (
          <ul className="card divide">
            {items.map((s, i) => (
              <li
                key={s.id}
                className="list-item-in flex flex-wrap items-center gap-3 px-4 py-3 sm:flex-nowrap"
                style={{ "--i": i } as CSSProperties}
              >
                <CliCube cli={s.cli} status="stopped" size={28} />
                <div className="min-w-0 flex-1">
                  <p className="trunc text-[13.5px] font-medium text-[var(--t1)]">{s.name}</p>
                  <p className="sub trunc">
                    {CLI_LABEL[s.cli]} · {s.project} · <span className="font-mono text-[11px]">{s.branch}</span>
                  </p>
                </div>
                <div className="text-right font-mono text-[11px] text-[var(--t3)]">
                  <p>{usage?.sessions[s.id] !== undefined ? formatBytes(usage.sessions[s.id]!) : "–"}</p>
                  <p className="text-[var(--t4)]">{s.trashed_at ? ago(s.trashed_at) : ""}</p>
                  {s.trashed_at && settings?.enabled !== false && settings?.days ? (
                    <p className="text-[var(--t4)]">{deletesIn(s.trashed_at, settings.days)}</p>
                  ) : null}
                </div>
                <div className="flex w-full justify-end gap-2 sm:w-auto">
                  <button type="button" className="btn sm" disabled={busy === s.id} onClick={() => restore(s)}>
                    <Icon name="restore" size={13} /> {busy === s.id ? "Restoring…" : "Restore"}
                  </button>
                  <button type="button" className="btn sm danger" onClick={() => setConfirm(s)}>
                    Delete for good
                  </button>
                </div>
              </li>
            ))}
          </ul>
        )}
      </div>
      {confirm === "empty" ? (
        <ConfirmSheet
          title="Empty the trash?"
          body={`${plural(items?.length ?? 0, "session")} and their workspaces (${formatBytes(total)}) are deleted for good, including any work that was never pushed. This cannot be undone.`}
          action="Empty trash"
          danger
          onConfirm={() => void empty()}
          onClose={() => setConfirm(null)}
        />
      ) : confirm ? (
        <ConfirmSheet
          title={`Delete ${confirm.name} for good?`}
          body="Its workspace and branch are deleted, including any work that was never pushed. This cannot be undone."
          action="Delete for good"
          danger
          onConfirm={() => void purge(confirm)}
          onClose={() => setConfirm(null)}
        />
      ) : null}
    </AppShell>
  );
}
