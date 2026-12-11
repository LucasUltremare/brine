import { cn } from "../brand";
import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Icon, type IconName } from "./icons";

export interface MenuItem {
  label: string;
  icon?: IconName;
  danger?: boolean;
  hint?: string;
  /** A second line under the label. */
  desc?: string;
  /** Marks the current choice with a check. */
  checked?: boolean;
  onSelect: () => void;
}

/** A ⋯ button with a popover menu. Esc and outside clicks close it. */
export function MenuButton({
  label,
  items,
  icon = "more",
  size = 30,
  header,
  text,
}: {
  label: string;
  items: (MenuItem | "sep")[];
  icon?: IconName;
  size?: number;
  header?: ReactNode;
  /** Shows this text next to the icon, as a dropdown trigger instead of an icon button. */
  text?: string;
}) {
  const [open, setOpen] = useState(false);
  const btn = useRef<HTMLButtonElement>(null);
  const pop = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState<{ top: number; left: number } | null>(null);

  useLayoutEffect(() => {
    if (!open || !btn.current) return;
    const r = btn.current.getBoundingClientRect();
    const w = 240;
    const h = pop.current?.offsetHeight ?? 200;
    const left = Math.max(8, Math.min(window.innerWidth - w - 8, r.right - w));
    const below = r.bottom + 6;
    setPos({ left, top: below + h > window.innerHeight - 8 ? Math.max(8, r.top - h - 6) : below });
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const close = (e: Event) => {
      if (e instanceof KeyboardEvent) {
        if (e.key === "Escape") {
          setOpen(false);
          btn.current?.focus();
        }
        return;
      }
      if (!pop.current?.contains(e.target as Node) && !btn.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener("pointerdown", close);
    document.addEventListener("keydown", close);
    window.addEventListener("resize", () => setOpen(false), { once: true });
    pop.current?.querySelector<HTMLElement>("button")?.focus();
    return () => {
      document.removeEventListener("pointerdown", close);
      document.removeEventListener("keydown", close);
    };
  }, [open, pos]);

  return (
    <>
      <button
        ref={btn}
        type="button"
        className={text ? "btn sm" : "icon-btn"}
        style={text ? undefined : { width: size, height: size }}
        aria-label={label}
        title={label}
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={(e) => {
          e.stopPropagation();
          setOpen((o) => !o);
        }}
      >
        {text ? <span>{text}</span> : null}
        <Icon name={icon} size={text ? 14 : 16} />
      </button>
      {open
        ? createPortal(
            <div
              ref={pop}
              role="menu"
              aria-label={label}
              className="pop pop-in fixed z-[70] w-60"
              style={pos ?? { visibility: "hidden", top: 0, left: 0 }}
            >
              {header}
              {items.map((it, i) =>
                it === "sep" ? (
                  <div key={i} className="mx-1 my-1 border-t border-[var(--line)]" />
                ) : (
                  <button
                    key={i}
                    type="button"
                    role={it.checked === undefined ? "menuitem" : "menuitemradio"}
                    aria-checked={it.checked}
                    className={cn("menu-item", it.danger && "danger")}
                    onClick={() => {
                      setOpen(false);
                      it.onSelect();
                    }}
                  >
                    {it.icon ? <Icon name={it.icon} size={15} /> : null}
                    <span className="flex-1 min-w-0">
                      <span className="trunc block">{it.label}</span>
                      {it.desc ? <span className="sub block">{it.desc}</span> : null}
                    </span>
                    {it.hint ? <span className="sub">{it.hint}</span> : null}
                    {it.checked ? <Icon name="check" size={14} /> : null}
                  </button>
                ),
              )}
            </div>,
            document.body,
          )
        : null}
    </>
  );
}
