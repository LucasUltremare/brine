import { describe, expect, it } from "vitest";
import { signInLink } from "./sign-in-link";

const url = "https://claude.ai/oauth/authorize?code=true&client_id=abc&state=xyz";

describe("signInLink", () => {
  it("reads the whole URL from an OSC 8 link, even when the text wraps", () => {
    const out = `Browser didn't open? Use the URL below\r\n\x1b]8;id=pegdv4;${url}\x1b\\https://claude.ai/oauth/au\r\nthorize?code=true\x1b]8;;\x1b\\\r\n`;
    expect(signInLink(out)).toBe(url);
  });

  it("accepts BEL as the OSC terminator", () => {
    expect(signInLink(`\x1b]8;;${url}\x07click\x1b]8;;\x07`)).toBe(url);
  });

  it("falls back to a plain URL", () => {
    expect(signInLink(`Open ${url}\r\n`)).toBe(url);
  });

  it("ignores links that are not a sign-in", () => {
    expect(signInLink("\x1b]8;;https://docs.anthropic.com/x\x07docs\x1b]8;;\x07")).toBeNull();
    expect(signInLink("Starting…")).toBeNull();
  });

  it("takes the latest link", () => {
    const newer = url.replace("xyz", "new");
    expect(signInLink(`\x1b]8;;${url}\x07a\x1b]8;;\x07 then \x1b]8;;${newer}\x07b\x1b]8;;\x07`)).toBe(newer);
  });
});
