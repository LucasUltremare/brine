import { cn } from "../brand";
import { chipOf, type Session } from "../lib/sessions";
import { Icon } from "./icons";

export function StatusChip({ session, sm }: { session: Pick<Session, "status" | "cli" | "attention">; sm?: boolean }) {
  const { kind, label } = chipOf(session);
  const glyph =
    kind === "working" || kind === "starting" ? (
      <i className="dot" />
    ) : kind === "waiting" ? (
      <Icon name="warn" size={11} stroke={2.4} />
    ) : kind === "done" ? (
      <Icon name="check" size={11} stroke={2.6} />
    ) : kind === "paused" ? (
      <Icon name="pause" size={10} stroke={2.6} />
    ) : kind === "error" ? (
      <Icon name="warn" size={11} stroke={2.2} />
    ) : (
      <Icon name="stop" size={9} stroke={2.4} />
    );
  return (
    <span className={cn("chip", kind, sm && "sm")}>
      {glyph}
      {label}
    </span>
  );
}

/** Tiny horizontal meter. */
export function Meter({ name, value, label }: { name: string; value: number; label: string }) {
  const pct = Math.max(0, Math.min(100, value));
  return (
    <span className={cn("meter", pct > 85 && "hot")} title={`${name} ${label}`}>
      <span className="k">{name}</span>
      <span className="bar">
        <i style={{ width: `${pct}%` }} />
      </span>
      <span className="v">{label}</span>
    </span>
  );
}

export function Switch({
  on,
  onChange,
  label,
  disabled,
}: {
  on: boolean;
  onChange: (v: boolean) => void;
  label: string;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={on}
      aria-label={label}
      disabled={disabled}
      className="switch"
      onClick={() => onChange(!on)}
    />
  );
}
