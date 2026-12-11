// A small Markdown reader for Brine's replies. It returns a tree, never HTML:
// the chat renders it as React elements, so nothing in a reply can inject
// markup. Covers what a chat answer uses: paragraphs, headings, lists, code
// blocks, quotes, rules, and inline bold, italic, code and links.

export type Inline =
  | { t: "text"; v: string }
  | { t: "b"; c: Inline[] }
  | { t: "i"; c: Inline[] }
  | { t: "code"; v: string }
  | { t: "a"; href: string; c: Inline[] }
  | { t: "br" };

export type Block =
  | { t: "p"; c: Inline[] }
  | { t: "h"; level: 1 | 2 | 3; c: Inline[] }
  | { t: "ul" | "ol"; start: number; items: Inline[][] }
  | { t: "pre"; lang: string; v: string }
  | { t: "quote"; c: Inline[] }
  | { t: "hr" };

/** Only web links are kept as links. */
export function safeHref(href: string): string | null {
  try {
    const u = new URL(href);
    return u.protocol === "https:" || u.protocol === "http:" ? u.href : null;
  } catch {
    return null;
  }
}

export function parseInline(s: string): Inline[] {
  const out: Inline[] = [];
  let text = "";
  const flush = () => {
    if (text) out.push({ t: "text", v: text });
    text = "";
  };
  let i = 0;
  while (i < s.length) {
    const ch = s[i];
    if (ch === "\\" && i + 1 < s.length && /[\\`*_[\]()#>-]/.test(s[i + 1]!)) {
      text += s[i + 1];
      i += 2;
      continue;
    }
    if (ch === "\n") {
      flush();
      out.push({ t: "br" });
      i++;
      continue;
    }
    if (ch === "`") {
      const end = s.indexOf("`", i + 1);
      if (end > i + 1) {
        flush();
        out.push({ t: "code", v: s.slice(i + 1, end) });
        i = end + 1;
        continue;
      }
    }
    if ((ch === "*" || ch === "_") && s[i + 1] === ch) {
      const end = s.indexOf(ch + ch, i + 2);
      if (end > i + 2) {
        flush();
        out.push({ t: "b", c: parseInline(s.slice(i + 2, end)) });
        i = end + 2;
        continue;
      }
    }
    if (ch === "*" || (ch === "_" && (i === 0 || /\W/.test(s[i - 1]!)))) {
      const end = s.indexOf(ch, i + 1);
      if (end > i + 1 && s[i + 1] !== " " && s[end - 1] !== " ") {
        flush();
        out.push({ t: "i", c: parseInline(s.slice(i + 1, end)) });
        i = end + 1;
        continue;
      }
    }
    if (ch === "[") {
      const close = s.indexOf("](", i + 1);
      const end = close > 0 ? s.indexOf(")", close + 2) : -1;
      if (close > i && end > close) {
        const href = safeHref(s.slice(close + 2, end).trim());
        const label = parseInline(s.slice(i + 1, close));
        flush();
        if (href) out.push({ t: "a", href, c: label });
        else out.push(...label);
        i = end + 1;
        continue;
      }
    }
    if (ch === "h" && /^https?:\/\/[^\s<>()]+/.test(s.slice(i)) && (i === 0 || /[\s(]/.test(s[i - 1]!))) {
      const m = /^https?:\/\/[^\s<>()]+/.exec(s.slice(i))!;
      let url = m[0];
      while (/[.,;:!?'"]$/.test(url)) url = url.slice(0, -1);
      const href = safeHref(url);
      if (href) {
        flush();
        out.push({ t: "a", href, c: [{ t: "text", v: url }] });
        i += url.length;
        continue;
      }
    }
    text += ch;
    i++;
  }
  flush();
  return out;
}

const fence = /^\s*(```|~~~)\s*([\w+-]*)\s*$/;
const bullet = /^\s*[-*+]\s+(.*)$/;
const numbered = /^\s*(\d{1,4})[.)]\s+(.*)$/;
const heading = /^(#{1,6})\s+(.*?)\s*#*\s*$/;

export function parseMarkdown(src: string): Block[] {
  const lines = src.replace(/\r\n?/g, "\n").split("\n");
  const out: Block[] = [];
  let para: string[] = [];
  const endPara = () => {
    if (para.length) out.push({ t: "p", c: parseInline(para.join("\n")) });
    para = [];
  };
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i]!;
    const f = fence.exec(line);
    if (f) {
      endPara();
      const body: string[] = [];
      i++;
      // An unclosed fence (still streaming) runs to the end.
      while (i < lines.length && !new RegExp(`^\\s*${f[1]}\\s*$`).test(lines[i]!)) body.push(lines[i++]!);
      out.push({ t: "pre", lang: f[2] ?? "", v: body.join("\n") });
      continue;
    }
    if (!line.trim()) {
      endPara();
      continue;
    }
    const h = heading.exec(line);
    if (h) {
      endPara();
      out.push({ t: "h", level: Math.min(h[1]!.length, 3) as 1 | 2 | 3, c: parseInline(h[2]!) });
      continue;
    }
    if (/^\s*([-*_])(\s*\1){2,}\s*$/.test(line)) {
      endPara();
      out.push({ t: "hr" });
      continue;
    }
    if (/^\s*>/.test(line)) {
      endPara();
      const q: string[] = [];
      while (i < lines.length && /^\s*>/.test(lines[i]!)) q.push(lines[i++]!.replace(/^\s*>\s?/, ""));
      i--;
      out.push({ t: "quote", c: parseInline(q.join("\n")) });
      continue;
    }
    const b = bullet.exec(line);
    const n = numbered.exec(line);
    if (b || n) {
      endPara();
      const kind = b ? "ul" : "ol";
      const re = b ? bullet : numbered;
      const items: string[] = [];
      const start = n ? Number(n[1]) : 1;
      while (i < lines.length) {
        const l = lines[i]!;
        const m = re.exec(l);
        if (m) items.push(m[m.length - 1]!);
        else if (l.trim() && /^\s{2,}/.test(l) && items.length) items[items.length - 1] += "\n" + l.trim();
        else break;
        i++;
      }
      i--;
      out.push({ t: kind, start, items: items.map(parseInline) });
      continue;
    }
    para.push(line);
  }
  endPara();
  return out;
}
