import { useEffect, useRef, type ReactNode } from "react";
import { Icon } from "./icons";

/** Bottom sheet on phones, centred dialog on wider screens. Esc and the backdrop close it. */
export function Sheet({
  title,
  onClose,
  children,
  wide,
}: {
  title: string;
  onClose: () => void;
  children: ReactNode;
  wide?: boolean;
}) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && onClose();
    document.addEventListener("keydown", onKey);
    ref.current?.querySelector<HTMLElement>("input, textarea, select, button:not([data-close])")?.focus();
    return () => document.removeEventListener("keydown", onKey);
  }, [onClose]);
  return (
    <div className="fixed inset-0 z-50 flex items-end justify-center sm:items-center sm:p-6" role="presentation">
      <button type="button" aria-label="Close" data-close className="scrim" onClick={onClose} />
      <div
        ref={ref}
        role="dialog"
        aria-modal="true"
        aria-label={title}
        className={`glass sheet-up pb-safe relative max-h-[92dvh] w-full overflow-y-auto overscroll-contain sm:max-h-[calc(100dvh-3rem)] ${wide ? "max-w-xl" : "max-w-md"} rounded-b-none px-5 pt-3 sm:rounded-b-[var(--r-2xl)] sm:px-6 sm:pt-5 sm:pb-6`}
      >
        <div className="mx-auto mb-3 h-1 w-10 rounded-full bg-[var(--g-600)] sm:hidden" />
        <div className="mb-4 flex items-center gap-3">
          <h2 className="h2 flex-1 text-[17px]">{title}</h2>
          <button
            type="button"
            data-close
            className="icon-btn hidden sm:inline-flex"
            aria-label="Close"
            onClick={onClose}
          >
            <Icon name="x" />
          </button>
        </div>
        {children}
      </div>
    </div>
  );
}

/** Label + control row used in forms. */
export function Field({ label, hint, children }: { label: string; hint?: ReactNode; children: ReactNode }) {
  return (
    <label className="block">
      <span className="label mb-2 block">{label}</span>
      {children}
      {hint ? <span className="sub mt-1.5 block">{hint}</span> : null}
    </label>
  );
}
