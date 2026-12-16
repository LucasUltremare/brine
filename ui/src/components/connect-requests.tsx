import { useCallback, useEffect, useState } from "react";
import { api, type MCPRequest } from "../lib/api";
import { useFeed, useFeedEvent } from "../lib/feed";
import { useReadOnly } from "../lib/me";
import { Icon } from "./icons";

/** The sign-ins of CLIs on other computers, waiting for this device. */
export function useMCPRequests(enabled: boolean): { list: MCPRequest[]; reload: () => void } {
  const [list, setList] = useState<MCPRequest[]>([]);
  const reload = useCallback(() => {
    if (!enabled) return;
    api
      .mcpRequests()
      .then(setList)
      .catch(() => setList([]));
  }, [enabled]);
  const { connected } = useFeed();
  useEffect(() => {
    if (connected) reload();
  }, [connected, reload]);
  useFeedEvent("mcp.requests", reload);
  // They expire after 5 minutes, unanswered: drop them on time.
  useEffect(() => {
    if (list.length === 0) return;
    const next = Math.min(...list.map((r) => Date.parse(r.expires_at))) - Date.now();
    const t = setTimeout(reload, Math.max(1000, next + 500));
    return () => clearTimeout(t);
  }, [list, reload]);
  return { list, reload };
}

/**
 * "Claude Code wants to control Brine", over every page of a device with
 * full access: the person picks the number that CLI's browser shows. The
 * right one lets it in, a wrong one denies it. View-only devices never see
 * these (the server refuses them too).
 */
export function ConnectRequests({ onError }: { onError: (m: string) => void }) {
  const readOnly = useReadOnly();
  const { list, reload } = useMCPRequests(!readOnly);
  const [busy, setBusy] = useState<string | null>(null);
  const [result, setResult] = useState<{ name: string; ok: boolean } | null>(null);
  useEffect(() => {
    if (!result) return;
    const t = setTimeout(() => setResult(null), 5000);
    return () => clearTimeout(t);
  }, [result]);
  if (readOnly) return null;
  const answer = (r: MCPRequest, n: number) => {
    setBusy(r.id);
    api
      .answerMCP(r.id, n)
      .then((a) => setResult({ name: r.name, ok: a.approved }))
      .catch((e: Error) => onError(e.message))
      .finally(() => {
        setBusy(null);
        reload();
      });
  };
  if (list.length === 0 && !result) return null;
  return (
    <div className="pt-safe pointer-events-none fixed inset-x-0 top-0 z-[75] px-3">
      <div className="mt-3 flex flex-col items-center gap-2">
        {list.map((r) => (
          <section
            key={r.id}
            className="pop pop-in pointer-events-auto w-full max-w-[400px] px-4 py-4"
            role="alertdialog"
            aria-label={`${r.name} wants to control Brine`}
          >
            <p className="flex items-center gap-2 text-[14px] text-[var(--t1)]">
              <Icon name="shield" size={16} className="c-wait shrink-0" />
              <b className="min-w-0 font-medium break-words">{`${r.name} wants to control Brine`}</b>
            </p>
            <p className="sub mt-1.5 text-[12.5px] leading-snug">
              Choose the number its browser shows. A wrong number denies it. Not you? Deny.
            </p>
            <div className="mt-3 grid grid-cols-3 gap-2" role="group" aria-label="Number shown on that computer">
              {r.options.map((n) => (
                <button
                  key={n}
                  type="button"
                  className="btn lg font-mono text-[20px] font-semibold"
                  disabled={busy === r.id}
                  onClick={() => answer(r, n)}
                >
                  {n}
                </button>
              ))}
            </div>
            <button type="button" className="btn sm wide mt-2" disabled={busy === r.id} onClick={() => answer(r, 0)}>
              Deny
            </button>
          </section>
        ))}
        {result ? (
          <p className="pop pop-in pointer-events-auto px-4 py-2.5 text-[13px] text-[var(--t1)]" role="status">
            {result.ok ? (
              <>
                <Icon name="check" size={13} className="c-green inline" /> {`${result.name} is connected.`}
              </>
            ) : (
              <>{`${result.name} was denied.`}</>
            )}
          </p>
        ) : null}
      </div>
    </div>
  );
}
