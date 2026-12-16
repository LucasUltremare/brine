import { afterEach, describe, expect, it, vi } from "vitest";
import { addChatFile, addSessionFile, filesIn, MAX_FILE } from "./files";

const file = (name: string, body = "x", type = "") => new File([body], name, { type });

function answer(status: number, body: unknown) {
  const calls: { url: string; init: RequestInit }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn((url: string, init: RequestInit) => {
      calls.push({ url, init });
      return Promise.resolve(new Response(JSON.stringify(body), { status }));
    }),
  );
  return calls;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("addChatFile", () => {
  it("sends the file itself to the chat's endpoint and answers its path", async () => {
    const calls = answer(201, { path: "/tmp/brine-files/0123abcd/shot.png", size: 4 });
    const f = file("shot one.png", "\x89PNG", "image/png");
    await expect(addChatFile(f)).resolves.toBe("/tmp/brine-files/0123abcd/shot.png");
    expect(calls).toHaveLength(1);
    expect(calls[0]?.url).toBe("/api/v1/chat/files?name=shot%20one.png");
    expect(calls[0]?.init.method).toBe("POST");
    expect(calls[0]?.init.body).toBe(f);
    expect((calls[0]?.init.headers as Record<string, string> | undefined)?.["Content-Type"]).toBe(
      "application/octet-stream",
    );
  });

  it("names a pasted image without a name", async () => {
    const calls = answer(201, { path: "/tmp/brine-files/0123abcd/file" });
    await addChatFile(file("", "x", "image/png"));
    expect(calls[0]?.url).toBe("/api/v1/chat/files?name=file");
  });

  it("says why the daemon refused it", async () => {
    answer(409, { error: "the session image brine-base:dev is older than this Brine" });
    await expect(addChatFile(file("a.txt"))).rejects.toThrow("older than this Brine");
  });

  it("refuses empty and too big files before sending", async () => {
    const calls = answer(201, { path: "/x" });
    await expect(addChatFile(file("empty.txt", ""))).rejects.toThrow("empty");
    const big = file("big.bin");
    Object.defineProperty(big, "size", { value: MAX_FILE + 1 });
    await expect(addChatFile(big)).rejects.toThrow("too big");
    expect(calls).toHaveLength(0);
  });
});

describe("addSessionFile", () => {
  it("goes to the session's endpoint", async () => {
    const calls = answer(201, { path: "/tmp/brine-files/0123abcd/a.log" });
    await addSessionFile("api 1", file("a.log"));
    expect(calls[0]?.url).toBe("/api/v1/sessions/api%201/files?name=a.log");
  });
});

describe("filesIn", () => {
  const data = (files: File[], text = "") => ({
    files: files as unknown as FileList,
    getData: (t: string) => (t === "text/plain" ? text : ""),
  });
  it("takes a pasted screenshot", () => {
    const shot = file("image.png", "x", "image/png");
    expect(filesIn(data([shot]))).toEqual([shot]);
  });
  it("leaves a paste with text to the text box", () => {
    expect(filesIn(data([file("cells.png")], "a\tb"))).toEqual([]);
  });
  it("takes every dropped file, text or not", () => {
    const fs = [file("a.txt"), file("b.png")];
    expect(filesIn(data(fs, "a.txt"), true)).toEqual(fs);
  });
  it("is empty without files", () => {
    expect(filesIn(null)).toEqual([]);
    expect(filesIn(data([]))).toEqual([]);
  });
});
