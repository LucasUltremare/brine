import { EXTRA_KEYS } from "../lib/keys";
import { Icon, PasteIcon } from "./icons";

/** The phone key bar: keys the on-screen keyboard lacks. Buttons never take focus from the terminal. */
export function KeyBar({
  ctrl,
  onCtrl,
  onKey,
  onPaste,
  onAttach,
}: {
  ctrl: boolean;
  onCtrl: () => void;
  onKey: (bytes: string) => void;
  onPaste: () => void;
  onAttach: () => void;
}) {
  return (
    <div
      role="toolbar"
      aria-label="Extra keys"
      className="flex gap-1.5 overflow-x-auto border-t border-[var(--line)] px-2 py-2 [scrollbar-width:none]"
    >
      {EXTRA_KEYS.map((k) => (
        <button
          key={k.id}
          type="button"
          className="keycap"
          aria-label={k.aria ?? k.label}
          aria-pressed={k.send ? undefined : ctrl}
          onPointerDown={(e) => e.preventDefault()}
          onClick={() => (k.send ? onKey(k.send) : onCtrl())}
        >
          {k.label}
        </button>
      ))}
      <button
        type="button"
        className="keycap"
        aria-label="Paste"
        onPointerDown={(e) => e.preventDefault()}
        onClick={onPaste}
      >
        <PasteIcon width={16} height={16} />
      </button>
      <button
        type="button"
        className="keycap"
        aria-label="Attach a photo or file"
        onPointerDown={(e) => e.preventDefault()}
        onClick={onAttach}
      >
        <Icon name="upload" size={16} />
      </button>
    </div>
  );
}
