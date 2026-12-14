import { LANGUAGES } from "../lib/i18n";
import { setLanguage, usePrefs } from "../lib/prefs";

/** Picks the language of this device's screen. */
export function LanguagePicker() {
  const { language } = usePrefs();
  return (
    <div className="seg" role="group" aria-label="Language">
      {LANGUAGES.map((l) => (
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
