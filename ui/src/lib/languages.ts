// The languages of Brine's screen. To add one: put its texts in
// src/i18n/<id>.json and a line here. English is the code's own.
export const LANGUAGES = [
  { id: "en", name: "English" },
  { id: "pt-BR", name: "Português (Brasil)" },
  { id: "fr", name: "Français" },
  { id: "es", name: "Español" },
] as const;

export type LanguageId = (typeof LANGUAGES)[number]["id"];

/** A choice on this device; auto: what the browser or the system prefers. */
export type Language = "auto" | LanguageId;

export function isLanguage(v: unknown): v is Language {
  return v === "auto" || LANGUAGES.some((l) => l.id === v);
}
