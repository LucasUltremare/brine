import { LANGUAGES, type Language } from "../lib/languages";
import { setLanguage, usePrefs } from "../lib/prefs";

const CHOICES: readonly { id: Language; name: string }[] = [{ id: "auto", name: "Automatic" }, ...LANGUAGES];

/** Picks the language of this device's screen. */
export function LanguagePicker() {
  const { language } = usePrefs();
  return (
    <div className="seg wrap" role="group" aria-label="Language">
      {CHOICES.map((l) => (
        <button
          key={l.id}
          type="button"
          lang={l.id === "auto" ? undefined : l.id}
          aria-pressed={language === l.id}
          onClick={() => setLanguage(l.id)}
        >
          {l.id === "auto" ? "Automatic" : l.name}
        </button>
      ))}
    </div>
  );
}
