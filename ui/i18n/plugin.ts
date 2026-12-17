import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import type { Plugin } from "vite";
import { transform } from "./transform";

const src = resolve(import.meta.dirname, "../src").replaceAll("\\", "/") + "/";
const dictionary = resolve(src, "i18n/pt-BR.json");

/** Files whose strings are never texts: the lookup itself, and the languages' own names. */
export const UNTRANSLATED = ["lib/i18n.ts", "lib/languages.ts"];

/** Puts the translation lookups in Brine's own source files (see transform.ts). */
export function i18n(): Plugin {
  let known = new Set<string>();
  return {
    name: "brine-i18n",
    enforce: "pre",
    buildStart() {
      known = new Set(Object.keys(JSON.parse(readFileSync(dictionary, "utf8")) as Record<string, string>));
    },
    transform(code, id) {
      const file = id.split("?")[0]!.replaceAll("\\", "/");
      if (!file.startsWith(src) || !/\.tsx?$/.test(file) || UNTRANSLATED.some((f) => file === src + f)) return null;
      const out = transform(file, code, (k) => known.has(k));
      if (!out.changed) return null;
      const from = JSON.stringify(`${src}lib/i18n.ts`);
      return { code: `import { t as __t, r as __r } from ${from}; ${out.code}`, map: null };
    },
  };
}
