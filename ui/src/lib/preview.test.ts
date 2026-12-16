import { describe, expect, it } from "vitest";
import { choosePort, FRAME_SANDBOX, previewMessage, readFrameMessage, stateOf, type PreviewState } from "./preview";

describe("preview", () => {
  it("keeps the chosen port while it listens, else picks a likely dev server", () => {
    const ports = [{ port: 8080 }, { port: 5173 }, { port: 9229 }];
    expect(choosePort([], 5173)).toBeUndefined();
    expect(choosePort(ports, 8080)).toBe(8080);
    expect(choosePort(ports, 1234)).toBe(5173);
    expect(choosePort([{ port: 9229 }, { port: 7000 }])).toBe(7000);
  });

  it("reads messages from the frame's own origin only", () => {
    const frame = "http://127.0.0.1:7440/__brine/enter?t=x";
    const msg = { brinePreview: { state: "no-server", port: 5173 } };
    expect(readFrameMessage({ origin: "http://127.0.0.1:7440", data: msg }, frame)).toEqual({
      state: "no-server",
      port: 5173,
    });
    for (const origin of ["http://127.0.0.1:7441", "http://127.0.0.1:7433", "null", "https://127.0.0.1:7440"])
      expect(readFrameMessage({ origin, data: msg }, frame)).toBeNull();
    expect(readFrameMessage({ origin: "http://127.0.0.1:7440", data: msg }, null)).toBeNull();
    for (const data of [null, "x", { brinePreview: "x" }, { brinePreview: { state: "<script>" } }, {}])
      expect(readFrameMessage({ origin: "http://127.0.0.1:7440", data }, frame)).toBeNull();
  });

  it("has a message for every state, and retries only what clears up", () => {
    const states: PreviewState[] = [
      "no-server",
      "port-closed",
      "starting",
      "session-off",
      "creating",
      "restarting",
      "lost",
      "old-image",
      "busy",
      "expired",
      "frame-refused",
      "no-preview-port",
      "view-only",
      "unavailable",
      "cloudflare",
    ];
    for (const s of states) expect(previewMessage(s, 5173).text.length).toBeGreaterThan(20);
    expect(previewMessage("port-closed", 5173).text).toContain("5173");
    for (const s of ["old-image", "view-only", "cloudflare", "unavailable", "frame-refused"] as const)
      expect(previewMessage(s).retry).toBe(false);
    for (const s of ["no-server", "starting", "restarting", "lost", "session-off", "no-preview-port"] as const)
      expect(previewMessage(s).retry).toBe(true);
    expect(previewMessage("cloudflare").text).toContain("Cloudflare Tunnel");
    expect(previewMessage("old-image").text).toContain("new session");
  });

  it("sandboxes the frame without letting it navigate the page or escape", () => {
    expect(FRAME_SANDBOX).toContain("allow-scripts");
    expect(FRAME_SANDBOX).not.toContain("top-navigation");
    expect(FRAME_SANDBOX).not.toContain("escape-sandbox");
  });

  it("reads a state from an API error", () => {
    expect(stateOf({ error: "x", state: "no-preview-port" })).toBe("no-preview-port");
    expect(stateOf(undefined)).toBeUndefined();
  });
});
