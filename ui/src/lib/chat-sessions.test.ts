import { describe, expect, it } from "vitest";
import { sessionsIn, type ChatMessage } from "./chat";

const msg = (parts: ChatMessage["parts"]): ChatMessage => ({
  id: "m",
  thread_id: "t",
  role: "assistant",
  parts,
  created_at: 0,
});

describe("sessionsIn", () => {
  const ss = [{ name: "api-1" }, { name: "api-10" }, { name: "web-2" }, { name: "docs-1" }];
  it("lists sessions named by tool calls, first mention first", () => {
    const m = msg([
      { type: "text", text: "docs-1 is mentioned only in prose" },
      { type: "tool", name: "read_output", input: '{"session":"web-2"}', output: "ok" },
      { type: "tool", name: "create_session", input: "{}", output: '{"name":"api-10","branch":"brine/api-10"}' },
    ]);
    expect(sessionsIn([m], ss).map((s) => s.name)).toEqual(["web-2", "api-10"]);
  });
  it("is empty without tool calls", () => {
    expect(sessionsIn([msg([{ type: "text", text: "api-1" }])], ss)).toEqual([]);
  });
});
