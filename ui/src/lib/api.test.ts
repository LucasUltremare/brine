import { describe, expect, it } from "vitest";
import { wsURL } from "./api";

describe("wsURL", () => {
  it("follows the page scheme", () => {
    expect(wsURL("/api/v1/events", { protocol: "http:", host: "127.0.0.1:7433" })).toBe(
      "ws://127.0.0.1:7433/api/v1/events",
    );
    expect(wsURL("/x", { protocol: "https:", host: "brine.example.ts.net" })).toBe("wss://brine.example.ts.net/x");
  });
});
