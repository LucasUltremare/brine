// Brine's texts are written in English, in the code, where they are used. At
// build time this finds them and puts a lookup in src/i18n/<language>.json
// around each one. Nothing to import, no keys to invent: write English, then
// add its translation (a test lists what is missing).
//
//   <p>Got {n} files</p>        → "Got {0} files"
//   <p>Run <code>x</code> now   → "Run {0} now"
//   `Could not open ${name}`    → "Could not open {0}"
//   plural(n, "file")           → "{0} file" and "{0} files"
//   t("failed")                 → "failed", for a word it would take for code
import ts from "typescript";

/** Properties and attributes that hold text whatever it looks like. */
const TEXT_PROPS = new Set(["title", "label", "aria-label", "placeholder", "alt", "sub", "hint", "lead", "body", "text", "desc", "note", "detail", "message"]); // prettier-ignore
/** Attributes that never hold text. */
const CODE_PROPS = new Set(["className", "style", "d", "id", "key", "type", "role", "href", "src", "name", "htmlFor", "icon", "c", "color", "rel", "fontFamily"]); // prettier-ignore
/** Calls whose arguments are never text. */
const CODE_CALLS = new Set(["cn", "fetch", "call", "querySelector", "querySelectorAll", "getElementById", "addEventListener", "removeEventListener", "matchMedia", "getItem", "setItem", "removeItem", "includes", "startsWith", "endsWith", "indexOf", "split", "setAttribute", "getPropertyValue", "createElement", "execCommand", "RegExp", "set"]); // prettier-ignore

const ENTITY: Record<string, string> = { amp: "&", lt: "<", gt: ">", quot: '"', apos: "'", nbsp: " ", rsquo: "’", lsquo: "‘", ldquo: "“", rdquo: "”", hellip: "…", middot: "·", rarr: "→", mdash: "—", ndash: "–", times: "×" }; // prettier-ignore

export interface Message {
  key: string;
  line: number;
}

/** Wraps the texts in a source file. `has` says which of them are translated. */
export function transform(file: string, code: string, has: (key: string) => boolean) {
  const src = ts.createSourceFile(file, code, ts.ScriptTarget.Latest, true, /x$/.test(file) ? ts.ScriptKind.TSX : ts.ScriptKind.TS); // prettier-ignore
  const messages: Message[] = [];
  const found = (key: string, at: ts.Node): boolean => {
    messages.push({ key, line: src.getLineAndCharacterOfPosition(at.getStart()).line + 1 });
    return has(key);
  };

  type Edit = [from: number, to: number, text: string];

  /** The source of a node, with the texts inside it wrapped. */
  const emit = (n: ts.Node, ui: boolean, from = n.getStart(), to = n.getEnd()): string => {
    const edits: Edit[] = [];
    visit(n, ui, edits);
    let out = "";
    let at = from;
    for (const [a, b, text] of edits.sort((x, y) => x[0] - y[0])) {
      if (a < at) continue;
      out += code.slice(at, a) + text;
      at = b;
    }
    return out + code.slice(at, to);
  };

  const visit = (n: ts.Node, ui: boolean, edits: Edit[]): void => {
    const all = (u = false) => n.forEachChild((c) => visit(c, u, edits));

    if (ts.isImportDeclaration(n) || ts.isExportDeclaration(n) || ts.isTypeNode(n) || ts.isInterfaceDeclaration(n))
      return;
    if (ts.isTypeAliasDeclaration(n) || ts.isCaseClause(n)) {
      if (ts.isCaseClause(n)) n.statements.forEach((s) => visit(s, false, edits));
      return;
    }
    if (ts.isJsxElement(n) && /^(code|kbd|pre)$/.test(n.openingElement.tagName.getText())) return all();
    if (ts.isJsxElement(n) || ts.isJsxFragment(n)) {
      if (ts.isJsxElement(n)) visit(n.openingElement, false, edits);
      children(n, edits);
      return;
    }
    if (ts.isJsxAttribute(n)) {
      const name = n.name.getText();
      if (CODE_PROPS.has(name) || !n.initializer) return;
      if (ts.isStringLiteral(n.initializer)) {
        const t = literal(n.initializer, n.initializer.text, [], TEXT_PROPS.has(name));
        if (t) edits.push([n.initializer.getStart(), n.initializer.getEnd(), `{${t}}`]);
      } else visit(n.initializer, TEXT_PROPS.has(name), edits);
      return;
    }
    if (ts.isJsxExpression(n) || ts.isParenthesizedExpression(n) || ts.isAsExpression(n)) return all(ui);
    if (ts.isConditionalExpression(n)) {
      visit(n.condition, false, edits);
      visit(n.whenTrue, ui, edits);
      visit(n.whenFalse, ui, edits);
      return;
    }
    if (ts.isBinaryExpression(n)) {
      const op = n.operatorToken.kind;
      const K = ts.SyntaxKind;
      if ([K.EqualsEqualsEqualsToken, K.ExclamationEqualsEqualsToken, K.InKeyword].includes(op)) {
        for (const side of [n.left, n.right]) if (!ts.isStringLiteralLike(side)) visit(side, false, edits);
        return;
      }
      const value = [K.BarBarToken, K.QuestionQuestionToken, K.PlusToken].includes(op);
      visit(n.left, ui && value, edits);
      visit(n.right, ui && (value || op === K.AmpersandAmpersandToken), edits);
      return;
    }
    if (ts.isPropertyAssignment(n)) {
      const name = ts.isIdentifier(n.name) || ts.isStringLiteral(n.name) ? n.name.text : "";
      if (!CODE_PROPS.has(name) || name === "name") visit(n.initializer, TEXT_PROPS.has(name), edits);
      return;
    }
    if (ts.isElementAccessExpression(n)) return visit(n.expression, false, edits);
    if (ts.isCallExpression(n) || ts.isNewExpression(n)) {
      const f = n.expression;
      const name = ts.isPropertyAccessExpression(f) ? f.name.text : ts.isIdentifier(f) ? f.text : "";
      const args = n.arguments ?? [];
      if (name === "plural" && args[1] && ts.isStringLiteralLike(args[1])) {
        found(`{0} ${args[1].text}`, n);
        found(`{0} ${args[1].text}s`, n);
        visit(args[0]!, false, edits);
        return;
      }
      if (name === "t" && args[0]) {
        if (ts.isStringLiteralLike(args[0])) found(args[0].text, n);
        args.slice(1).forEach((a) => visit(a, true, edits));
        return;
      }
      visit(f, false, edits);
      for (const a of args) if (!CODE_CALLS.has(name) || !ts.isStringLiteralLike(a)) visit(a, false, edits);
      return;
    }
    if (ts.isTaggedTemplateExpression(n)) return;
    if (ts.isStringLiteralLike(n)) {
      const t = literal(n, n.text, [], ui);
      if (t) edits.push([n.getStart(), n.getEnd(), t]);
      return;
    }
    if (ts.isTemplateExpression(n)) {
      const text = n.head.text + n.templateSpans.map((s, i) => `{${i}}${s.literal.text}`).join("");
      const t = literal(n, text, n.templateSpans.map((s) => s.expression), ui); // prettier-ignore
      if (t) edits.push([n.getStart(), n.getEnd(), t]);
      else n.templateSpans.forEach((s) => visit(s.expression, ui, edits));
      return;
    }
    all();
  };

  /** The call that replaces a string, or null when it is not a translated text. */
  const literal = (n: ts.Node, text: string, args: ts.Expression[], ui: boolean): string | null => {
    const key = text.trim();
    if (!isText(key, ui)) return null;
    if (!found(key, n)) return null;
    const lead = text.slice(0, text.length - text.trimStart().length);
    const trail = text.slice(text.trimEnd().length);
    const call = `__t(${[JSON.stringify(key), ...args.map((a) => emit(a, true))].join(", ")})`;
    return lead || trail ? `(${JSON.stringify(lead)} + ${call} + ${JSON.stringify(trail)})` : call;
  };

  /** A sentence with elements in the middle stays one message. */
  const children = (n: ts.JsxElement | ts.JsxFragment, edits: Edit[]): void => {
    const kids = n.children.map((c) => ({ c, text: textOf(c) }));
    const solid = kids.map((k) => k.text !== null && /\S/.test(k.text));
    const first = solid.indexOf(true);
    const last = solid.lastIndexOf(true);
    const run = first < 0 ? [] : kids.slice(first, last + 1);
    let raw = "";
    const args: ts.Node[] = [];
    for (const k of run) {
      if (k.text !== null) raw += k.text;
      else if (!ts.isJsxExpression(k.c) || k.c.expression) {
        raw += `{${args.length}}`;
        args.push(ts.isJsxExpression(k.c) ? k.c.expression! : k.c);
      }
    }
    const key = raw.trim().replace(/ +/g, " ");
    const wrapped = isText(key, true) && found(key, n);
    kids.forEach((k, i) => {
      if (!wrapped || i < first || i > last) visit(k.c, true, edits);
    });
    if (!wrapped) return;
    const lead = raw.startsWith(" ") ? '{" "}' : "";
    const trail = raw.endsWith(" ") ? '{" "}' : "";
    const call = [JSON.stringify(key), ...args.map((a) => emit(a, true))].join(", ");
    edits.push([
      run[0]!.c.getFullStart(),
      run.at(-1)!.c.getEnd(),
      `${lead}{${args.length ? "__r" : "__t"}(${call})}${trail}`,
    ]);
  };

  const body = emit(src, false, 0, code.length);
  return { code: body, changed: body !== code, messages };
}

function isText(s: string, ui: boolean): boolean {
  const words = s.replace(/\{\d+\}/g, " ");
  if (!/[A-Za-z]{2}/.test(words)) return false;
  if (ui) return true;
  if (/^[/.#@]|^https?:/.test(s) || /[{}=]|;(?! )|--|^\w+\/\w+/.test(words.trim())) return false;
  // A word next to a value: "by {0}", "Forgot {0}.", "{0} live{1}".
  if (/\{\d/.test(s) && /(^|[\s(}])[A-Za-z][a-z]+([.…:,](?=\s|$)|(?=[\s{)]|$))/.test(s)) return true;
  return /[A-Za-z][a-z]*[,.…:]? +[A-Za-z(]/.test(words) || /^[A-Z][a-z]+[….]?$/.test(words.trim());
}

/** What a child renders as text, with JSX's own rules for spaces; null if it is something else. */
function textOf(c: ts.JsxChild): string | null {
  if (ts.isJsxExpression(c)) return c.expression && ts.isStringLiteral(c.expression) ? c.expression.text : null;
  if (!ts.isJsxText(c)) return null;
  const lines = c.text.split(/\r?\n/);
  return lines
    .map((l, i) => {
      if (i > 0) l = l.replace(/^[ \t]+/, "");
      if (i < lines.length - 1) l = l.replace(/[ \t]+$/, "");
      return l;
    })
    .filter((l, i) => l || lines.length === 1 || (i === 0 && l))
    .join(" ")
    .replace(/&(\w+);/g, (all, e: string) => ENTITY[e] ?? all);
}
