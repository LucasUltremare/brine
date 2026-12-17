import { existsSync, readdirSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import { pickLanguage } from "../src/lib/i18n";
import { LANGUAGES } from "../src/lib/languages";
import { UNTRANSLATED } from "./plugin";
import { transform } from "./transform";

const src = resolve(import.meta.dirname, "../src");
const files = readdirSync(src, { recursive: true, encoding: "utf8" }).filter(
  (f) => /(?<!\.test)\.tsx?$/.test(f) && !UNTRANSLATED.includes(f.replaceAll("\\", "/")),
);
const used = new Map<string, string>();
for (const f of files)
  for (const m of transform(f, readFileSync(resolve(src, f), "utf8"), () => false).messages)
    used.set(m.key, `${f}:${m.line}`);

const run = (code: string, ...known: string[]) => transform("x.tsx", code, (k) => known.includes(k));
const keys = (code: string) => run(code).messages.map((m) => m.key);

const dir = resolve(src, "i18n");
const translated = LANGUAGES.map((l) => l.id).filter((id) => id !== "en");

it("has a file for each language, and each file is a language", () => {
  const json = readdirSync(dir).filter((f) => f.endsWith(".json"));
  expect(json.sort()).toEqual(translated.map((id) => `${id}.json`).sort());
});

describe.each(translated)("src/i18n/%s.json", (id) => {
  const file = resolve(dir, `${id}.json`);
  const dict = existsSync(file) ? (JSON.parse(readFileSync(file, "utf8")) as Record<string, string>) : {};
  it("has every text (one that stays as it is has itself as the translation)", () => {
    expect([...used].filter(([k]) => !(k in dict)).map(([k, at]) => `${at}  ${k}`)).toEqual([]);
  });
  it("has no text that is gone", () => {
    expect(Object.keys(dict).filter((k) => !used.has(k))).toEqual([]);
  });
  it("keeps the values in each text", () => {
    const values = (s: string) => [...new Set(s.match(/\{\d+\}/g))].sort().join();
    expect(Object.entries(dict).filter(([k, v]) => !v || values(k) !== values(v))).toEqual([]);
  });
});

describe("transform", () => {
  it("wraps text, attributes and templates", () => {
    const key = ["Open it", "Close {0}", "Got {0}, at last"];
    expect(run('<b title="Open it">Open it</b>', ...key).code).toBe('<b title={__t("Open it")}>{__t("Open it")}</b>');
    expect(run("const x = `Close ${name}`", ...key).code).toBe('const x = __t("Close {0}", name)');
    expect(run("<p>Got <b>{n}</b>, at last</p>", ...key).code).toBe('<p>{__r("Got {0}, at last", <b>{n}</b>)}</p>');
  });
  it("keeps the spaces around a text, and what is not translated", () => {
    expect(run("<p><I /> Open it <I /></p>", "Open it").code).toBe('<p><I />{" "}{__t("Open it")}{" "}<I /></p>');
    expect(run("<p>Something else</p>").changed).toBe(false);
  });
  it("translates inside the values of a text", () => {
    expect(run('<p>Is {on ? "ready" : "off now"} here</p>', "Is {0} here", "ready").code).toBe(
      '<p>{__r("Is {0} here", on ? __t("ready") : "off now")}</p>',
    );
  });
  it("leaves code alone", () => {
    expect(
      keys(`
        import x from "Some module";
        const a: "Some type" = y;
        if (z === "Some value") fetch("/api/some thing");
        const c = <i className={cn("flex items-center", on && "text-white")} style={{ width: "Some width" }} />;
        const d = <code>brine up</code>;
      `),
    ).toEqual([]);
  });
  it("counts a plural as two texts", () => {
    expect(keys('plural(n, "new file")')).toEqual(["{0} new file", "{0} new files"]);
  });
});

describe("pickLanguage", () => {
  it("follows the device, unless a language was chosen", () => {
    expect(pickLanguage("auto", "pt-PT")).toBe("pt-BR");
    expect(pickLanguage("auto", "en-GB")).toBe("en");
    expect(pickLanguage("auto", "ptx")).toBe("en");
    expect(pickLanguage("en", "pt-BR")).toBe("en");
    expect(pickLanguage("pt-BR", "en-US")).toBe("pt-BR");
    expect(pickLanguage("auto", "fr-CA")).toBe("fr");
    expect(pickLanguage("auto", "FR")).toBe("fr");
    expect(pickLanguage("auto", "fry")).toBe("en");
    expect(pickLanguage("fr", "pt-BR")).toBe("fr");
    expect(pickLanguage("auto", "es-MX")).toBe("es");
    expect(pickLanguage("auto", "es-419")).toBe("es");
    expect(pickLanguage("auto", "est")).toBe("en");
    expect(pickLanguage("es", "fr-FR")).toBe("es");
  });
});
