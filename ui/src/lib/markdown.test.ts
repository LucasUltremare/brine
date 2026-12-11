import { describe, expect, it } from "vitest";
import { parseInline, parseMarkdown, safeHref } from "./markdown";

describe("markdown", () => {
  it("reads inline marks", () => {
    expect(parseInline("a **b** *c* `d` [e](https://x.dev/y)")).toEqual([
      { t: "text", v: "a " },
      { t: "b", c: [{ t: "text", v: "b" }] },
      { t: "text", v: " " },
      { t: "i", c: [{ t: "text", v: "c" }] },
      { t: "text", v: " " },
      { t: "code", v: "d" },
      { t: "text", v: " " },
      { t: "a", href: "https://x.dev/y", c: [{ t: "text", v: "e" }] },
    ]);
  });

  it("keeps only web links", () => {
    expect(safeHref("javascript:alert(1)")).toBeNull();
    expect(parseInline("[x](javascript:alert(1))")).toEqual([
      { t: "text", v: "x" },
      { t: "text", v: ")" },
    ]);
    expect(parseInline("see https://github.com/a/b.")).toEqual([
      { t: "text", v: "see " },
      { t: "a", href: "https://github.com/a/b", c: [{ t: "text", v: "https://github.com/a/b" }] },
      { t: "text", v: "." },
    ]);
  });

  it("leaves snake_case and lone stars alone", () => {
    expect(parseInline("list_sessions and 2 * 3")).toEqual([{ t: "text", v: "list_sessions and 2 * 3" }]);
  });

  it("reads blocks", () => {
    const md = "# Title\n\nHello\nworld\n\n- one\n- two\n\n2. a\n3. b\n\n```go\nx := 1\n```\n> quoted\n\n---";
    expect(parseMarkdown(md).map((b) => b.t)).toEqual(["h", "p", "ul", "ol", "pre", "quote", "hr"]);
    const blocks = parseMarkdown(md);
    expect(blocks[3]).toMatchObject({ t: "ol", start: 2 });
    expect(blocks[4]).toEqual({ t: "pre", lang: "go", v: "x := 1" });
    expect(blocks[1]).toEqual({
      t: "p",
      c: [{ t: "text", v: "Hello" }, { t: "br" }, { t: "text", v: "world" }],
    });
  });

  it("shows an unclosed code block while it streams", () => {
    expect(parseMarkdown("```\nnpm i")).toEqual([{ t: "pre", lang: "", v: "npm i" }]);
  });
});
