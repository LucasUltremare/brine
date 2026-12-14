import { useCallback, useEffect, useState } from "react";
import { api } from "../lib/api";
import { useFeed } from "../lib/feed";
import { useReadOnly } from "../lib/me";
import {
  memoryVisible,
  projectChips,
  sourceOf,
  useMemories,
  useMemoryDetail,
  useMemorySettings,
  useMemoryStatus,
  NO_FILTER,
  type Memory,
  type MemoryFilter,
} from "../lib/memory";
import { navigate, type Route } from "../lib/router";
import { AGENT_PROJECT } from "../lib/sessions";
import { Icon } from "../components/icons";
import {
  AddMemorySheet,
  EditMemorySheet,
  ForgetMemorySheet,
  MemoryDetailView,
  MemoryEmpty,
  MemoryFilters,
  MemoryList,
} from "../components/memory-parts";
import { Sheet } from "../components/sheet";
import { AppShell, PageTitle } from "../components/shell";

type OnError = (m: string) => void;

const open = (id: string) => navigate(`/memory/${encodeURIComponent(id)}`);
const close = () => navigate("/memory", true);

export function MemoryPage({ route, id, onError }: { route: Route; id: string | null; onError: OnError }) {
  const settings = useMemorySettings();
  const on = memoryVisible(settings);
  const readOnly = useReadOnly();
  const { projects: all } = useFeed();
  const projects = all.filter((p) => p.name !== AGENT_PROJECT);
  const [filter, setFilter] = useState<MemoryFilter>(NO_FILTER);
  const [adding, setAdding] = useState(false);
  const { list, loaded, error, more, loadMore } = useMemories(filter, on);
  const { status } = useMemoryStatus(on);
  const now = Date.now();
  const chips = projectChips(status?.per_project, projects);
  const filtered = !!(filter.project || filter.kind || filter.q.trim());

  return (
    <AppShell
      route={route}
      onError={onError}
      title={<PageTitle sub={on ? "What your sessions decided and fixed" : undefined}>Memory</PageTitle>}
      actions={
        on && !readOnly ? (
          <button type="button" className="btn primary" onClick={() => setAdding(true)}>
            <Icon name="plus" size={14} /> <span className="hidden sm:inline">Add a memory</span>
            <span className="sm:hidden">Add</span>
          </button>
        ) : null
      }
    >
      <div className="mx-auto max-w-3xl">
        {settings === null ? (
          <div className="card h-40 animate-pulse opacity-60" />
        ) : !on ? (
          <p className="sub mt-10 text-center">
            Memory is off.{" "}
            <button type="button" className="link" onClick={() => navigate("/settings/memory")}>
              Settings → Memory
            </button>
          </p>
        ) : (
          <>
            <label className="field mb-3">
              <Icon name="search" size={15} className="text-[var(--t3)]" />
              <input
                type="search"
                value={filter.q}
                onChange={(e) => setFilter({ ...filter, q: e.target.value })}
                placeholder="Search memory"
                aria-label="Search memory"
                className="min-w-0 flex-1 bg-transparent outline-none"
              />
            </label>
            <MemoryFilters filter={filter} projects={chips} onChange={setFilter} />
            <div className="mt-3">
              {error ? (
                <p className="sub c-red mt-10 text-center">{error}</p>
              ) : !loaded ? (
                <div className="card h-40 animate-pulse opacity-60" />
              ) : list.length === 0 ? (
                <MemoryEmpty filtered={filtered} onAdd={readOnly ? undefined : () => setAdding(true)} />
              ) : (
                <>
                  <MemoryList list={list} now={now} onOpen={open} />
                  {more ? (
                    <div className="mt-4 flex justify-center">
                      <button type="button" className="btn" onClick={loadMore}>
                        Show older
                      </button>
                    </div>
                  ) : null}
                </>
              )}
            </div>
          </>
        )}
      </div>
      {on && adding ? (
        <AddMemorySheet
          projects={projects}
          initialProject={filter.project || undefined}
          onClose={() => setAdding(false)}
        />
      ) : null}
      {on && id ? <MemorySheet id={id} readOnly={readOnly} onError={onError} /> : null}
    </AppShell>
  );
}

/** The detail: a sheet on a phone, a dialog on a wider screen. */
function MemorySheet({ id, readOnly, onError }: { id: string; readOnly: boolean; onError: OnError }) {
  const { detail, set } = useMemoryDetail(id);
  const { sessions } = useFeed();
  const [dialog, setDialog] = useState<"edit" | "forget" | null>(null);
  // A new memory (a Connected one was opened) starts without a dialog.
  useEffect(() => setDialog(null), [id]);
  const update = useCallback(
    (m: Memory) => {
      if (detail && detail !== "gone") set({ ...detail, memory: m });
    },
    [detail, set],
  );

  if (detail === "gone")
    return (
      <Sheet title="Memory" onClose={close}>
        <p className="sub">This memory was forgotten.</p>
      </Sheet>
    );
  if (!detail)
    return (
      <Sheet title="Memory" onClose={close}>
        <div className="card h-32 animate-pulse opacity-60" />
      </Sheet>
    );
  const m = detail.memory;
  if (dialog === "edit")
    return (
      <EditMemorySheet
        m={m}
        onSave={(patch) => api.editMemory(m.id, patch).then(update)}
        onClose={() => setDialog(null)}
      />
    );
  if (dialog === "forget")
    return (
      <ForgetMemorySheet
        onConfirm={() =>
          void api
            .forgetMemory(m.id)
            .then(close)
            .catch((e: Error) => onError(e.message))
        }
        onClose={() => setDialog(null)}
      />
    );
  return (
    <Sheet title="Memory" onClose={close} wide>
      <MemoryDetailView
        m={m}
        connected={detail.connected ?? []}
        source={sourceOf(m, sessions)}
        now={Date.now()}
        readOnly={readOnly}
        onOpen={open}
        onEdit={() => setDialog("edit")}
        onPin={(pinned) =>
          void api
            .editMemory(m.id, { pinned })
            .then(update)
            .catch((e: Error) => onError(e.message))
        }
        onForget={() => setDialog("forget")}
      />
    </Sheet>
  );
}
