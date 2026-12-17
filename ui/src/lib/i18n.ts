// The language of this device's screen. The texts are English in the code; the
// build puts t() and r() around them (ui/i18n/transform.ts), so almost no file
// uses this one by itself.
import { createElement, Fragment, type ReactNode } from "react";
import { LANGUAGES, type Language, type LanguageId } from "./languages";
import { savedLanguage } from "./prefs";

/** The language to show for a choice, on a device that prefers `device`. */
export function pickLanguage(choice: Language, device: string): LanguageId {
  if (choice !== "auto") return choice;
  const want = device.toLowerCase().split(/[-_]/)[0];
  return LANGUAGES.find((l) => l.id.toLowerCase().split("-")[0] === want)?.id ?? "en";
}

// Read once: many texts are constants. Changing it loads the page again.
export const language: LanguageId =
  typeof document === "undefined" ? "en" : pickLanguage(savedLanguage(), navigator.language);

/** The locale for dates: the browser's own, unless another language was chosen. */
export const locale = typeof document !== "undefined" && savedLanguage() !== "auto" ? language : undefined;

const rules = new Intl.PluralRules(language);

/**
 * Whether n takes the singular: 1 in English, 0 and 1 in French. Brazilian
 * Portuguese says "0 arquivos", though CLDR counts 0 as singular there too.
 */
export function singular(n: number): boolean {
  return language === "pt-BR" ? n === 1 : rules.select(n) === "one";
}

// Each language is its own file in the bundle; a device downloads only its own.
const dictionaries = import.meta.glob<Record<string, string>>("../i18n/*.json", { import: "default" });
let texts: Record<string, string> = {};

/**
 * Loads this device's texts. main.tsx waits for it before it loads the rest of
 * the app, whose constants read them. If they cannot load, the page is English.
 * Resolves to the language the page shows.
 */
export async function loadTexts(lang: LanguageId = language): Promise<LanguageId> {
  const load = dictionaries[`../i18n/${lang}.json`];
  if (!load) return "en";
  try {
    texts = await load();
    return lang;
  } catch (e) {
    console.warn(`Brine: could not load the ${lang} texts; showing English.`, e);
    return "en";
  }
}

/** A text in this device's language, with {0}, {1}… filled in. */
export function t(key: string, ...args: (string | number | boolean | null | undefined)[]): string {
  return (texts[key] ?? key).replace(/\{(\d+)\}/g, (_, i: string) => {
    const v = args[Number(i)];
    return v === null || v === undefined || typeof v === "boolean" ? "" : String(v);
  });
}

/** The same for a text with elements in it. */
export function r(key: string, ...args: ReactNode[]): ReactNode {
  const parts = (texts[key] ?? key).split(/\{(\d+)\}/).map((p, i) => (i % 2 ? args[Number(p)] : p));
  return createElement(Fragment, null, ...parts);
}
