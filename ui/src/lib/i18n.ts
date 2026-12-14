// The language of this device's screen. The texts are English in the code; the
// build puts t() and r() around them (ui/i18n/transform.ts), so almost no file
// uses this one by itself.
import { createElement, Fragment, type ReactNode } from "react";
import ptBR from "../i18n/pt-BR.json";
import { savedLanguage, type Language } from "./prefs";

export const LANGUAGES: readonly { id: Language; name: string }[] = [
  { id: "auto", name: "Automatic" },
  { id: "en", name: "English" },
  { id: "pt-BR", name: "Português (Brasil)" },
];

/** The language to show for a choice, on a device that prefers `device`. */
export function pickLanguage(choice: Language, device: string): "en" | "pt-BR" {
  if (choice !== "auto") return choice;
  return /^pt\b/i.test(device) ? "pt-BR" : "en";
}

// Read once: many texts are constants. Changing it loads the page again.
export const language = typeof document === "undefined" ? "en" : pickLanguage(savedLanguage(), navigator.language);
const texts: Record<string, string> = language === "pt-BR" ? ptBR : {};

/** The locale for dates: the browser's own, unless another language was chosen. */
export const locale = typeof document !== "undefined" && savedLanguage() !== "auto" ? language : undefined;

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
