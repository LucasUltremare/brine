import { describe, expect, it } from "vitest";
import { mcpOverSSH, sshTarget } from "./agent";

describe("the SSH line for another computer", () => {
  it("uses Brine's account at the address the page came from", () => {
    expect(sshTarget("jardel", "100.64.1.2")).toBe("jardel@100.64.1.2");
    expect(sshTarget("lucas", "box.tail1234.ts.net")).toBe("lucas@box.tail1234.ts.net");
    expect(sshTarget("lucas", "[fd7a::1]")).toBe("lucas@fd7a::1");
    expect(mcpOverSSH("codex", "/usr/local/bin/brine", "lucas@10.0.0.5")).toBe(
      "codex mcp add brine -- ssh lucas@10.0.0.5 /usr/local/bin/brine mcp stdio",
    );
  });

  it("keeps the placeholder when the address says nothing about SSH", () => {
    for (const host of ["localhost", "127.0.0.1", "::1", "[::1]", "brine.localhost"]) {
      expect(sshTarget("lucas", host)).toBeUndefined();
    }
    expect(sshTarget("lucas", "brine.example.com", "brine.example.com")).toBeUndefined();
    expect(sshTarget(undefined, "10.0.0.5")).toBeUndefined();
    expect(mcpOverSSH("claude")).toBe("claude mcp add --scope user brine ssh you@server brine mcp stdio");
  });

  it("never puts an odd account name in a shell line", () => {
    expect(sshTarget("DOMAIN\\me; rm -rf ~", "10.0.0.5")).toBe("you@10.0.0.5");
  });
});
