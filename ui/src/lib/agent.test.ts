import { describe, expect, it } from "vitest";
import { remoteBase, remoteLine } from "./agent";
import type { Address } from "./api";

describe("the address a CLI on another computer uses", () => {
  const ts: Address = { kind: "tailscale", url: "https://brine-x7k2.tail1234.ts.net", secure: true };
  const cf: Address = { kind: "tunnel", url: "https://brine.example.com", secure: true };
  const lan: Address = { kind: "lan", url: "http://192.168.1.20:7433", secure: false };
  const local: Address = { kind: "local", url: "http://127.0.0.1:7433", secure: false };

  it("is the HTTPS address this page was opened with", () => {
    expect(remoteBase("https://brine.example.com", [ts, cf])).toEqual({
      url: "https://brine.example.com",
      private: false,
    });
    expect(remoteBase("https://brine-x7k2.tail1234.ts.net", [ts, cf])).toEqual({ url: ts.url, private: true });
  });

  it("is Brine's best HTTPS address when the page came over plain HTTP", () => {
    expect(remoteBase("http://127.0.0.1:7433", [ts, cf, lan, local])).toEqual({ url: ts.url, private: true });
    expect(remoteBase("http://192.168.1.20:7433", [lan, cf, local])).toEqual({ url: cf.url, private: false });
  });

  it("is none without HTTPS: plain HTTP would expose the sign-in", () => {
    expect(remoteBase("http://192.168.1.20:7433", [lan, local])).toBeUndefined();
    expect(
      remoteBase("http://127.0.0.1:7433", [{ ...ts, url: "http://brine-x7k2.tail1234.ts.net", secure: false }]),
    ).toBeUndefined();
  });
});

describe("the line for each CLI", () => {
  const base = "https://brine.example.com/";

  it("matches each CLI's own commands", () => {
    expect(remoteLine("claude", base)).toBe(
      "claude mcp remove --scope user brine; claude mcp add --scope user --transport http brine https://brine.example.com/mcp; claude mcp login brine",
    );
    expect(remoteLine("codex", base)).toBe("codex mcp add brine --url https://brine.example.com/mcp");
    expect(remoteLine("gemini", base)).toBe(
      "gemini mcp add --scope user --transport http brine https://brine.example.com/mcp",
    );
  });

  it("lets Gemini CLI sign in on Tailscale's private addresses", () => {
    const g = remoteLine("gemini", "https://brine-x7k2.tail1234.ts.net", true);
    expect(g).toMatch(
      /^gemini mcp add --scope user --transport http brine https:\/\/brine-x7k2\.tail1234\.ts\.net\/mcp && node -e "/,
    );
    expect(g).toContain("allowPrivateNetwork:true");
    expect(remoteLine("codex", base, true)).toBe(remoteLine("codex", base));
  });

  it("is the same line `brine mcp` prints", () => {
    // cmd/brine/mcpremote_test.go expects this exact text too.
    expect(remoteLine("gemini", "https://b.ts.net", true)).toBe(GEMINI_TS);
  });
});

const GEMINI_TS =
  "gemini mcp add --scope user --transport http brine https://b.ts.net/mcp && " +
  `node -e "const p=require('path').join(require('os').homedir(),'.gemini','settings.json'),fs=require('fs'),` +
  `s=JSON.parse(fs.readFileSync(p,'utf8'));s.mcpServers.brine.oauth={...s.mcpServers.brine.oauth,allowPrivateNetwork:true};` +
  `fs.writeFileSync(p,JSON.stringify(s,null,2))"`;
