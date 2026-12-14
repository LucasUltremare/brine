import { cn } from "../brand";
import { useState } from "react";
import { api } from "../lib/api";
import { useReadOnly } from "../lib/me";
import { navigate } from "../lib/router";
import { activityText, type Session } from "../lib/sessions";
import { Icon } from "./icons";

/**
 * The permission prompt a session waits on, with Allow and Deny. Allow picks
 * the CLI's default choice ("Yes"); Deny dismisses the prompt. Without hooks
 * telling what is asked (Codex), it offers to open the session instead.
 */
export function AskBar({
  session: s,
  onError,
  className,
}: {
  session: Session;
  onError: (m: string) => void;
  className?: string;
}) {
  const readOnly = useReadOnly();
  const [busy, setBusy] = useState(false);
  const act = s.activity ? activityText(s.activity) : null;
  const answer = (allow: boolean) => {
    setBusy(true);
    api
      .answer(s.id, allow)
      .catch((e: Error) => onError(e.message))
      .finally(() => setBusy(false));
  };
  return (
    <div className={cn("ask", className)}>
      <Icon name="shield" size={14} />
      <span className="q trunc" title={act ? `${act.verb} ${act.detail}` : undefined}>
        {act ? (
          <>
            <span className="t4">{act.verb}</span> {act.detail}
          </>
        ) : (
          "Waiting for your answer"
        )}
      </span>
      {readOnly ? null : act ? (
        <>
          <button
            type="button"
            className="btn sm"
            disabled={busy}
            aria-label={`Deny ${s.name}`}
            onClick={() => answer(false)}
          >
            Deny
          </button>
          <button
            type="button"
            className="btn sm primary"
            disabled={busy}
            aria-label={`Allow ${s.name}`}
            onClick={() => answer(true)}
          >
            Allow
          </button>
        </>
      ) : (
        <button type="button" className="btn sm" onClick={() => navigate(`/s/${encodeURIComponent(s.name)}`)}>
          Answer
        </button>
      )}
    </div>
  );
}
