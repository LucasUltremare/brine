// Files handed to a session or to Brine's chat: pasted screenshots, dropped
// files. They go to the container's memory and are removed by themselves.
import { ApiError } from "./api";

/** Must match session.MaxFile. */
export const MAX_FILE = 20 * 1024 * 1024;

async function upload(path: string, f: File): Promise<string> {
  if (f.size > MAX_FILE) throw new Error(`${f.name} is too big (at most 20 MB)`);
  if (f.size === 0) throw new Error(`${f.name} is empty, or a folder`);
  let res: Response;
  try {
    res = await fetch(`${path}?name=${encodeURIComponent(f.name || "file")}`, {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/octet-stream" },
      body: f,
      signal: AbortSignal.timeout(5 * 60_000),
    });
  } catch {
    throw new Error(`Could not send ${f.name} to Brine.`);
  }
  const j = (await res.json().catch(() => ({}))) as { path?: string; error?: string };
  if (!res.ok || !j.path) throw new ApiError(j.error ?? `HTTP ${res.status}`, res.status);
  return j.path;
}

/** Puts a file in a running session; answers its path there. */
export const addSessionFile = (session: string, f: File) =>
  upload(`/api/v1/sessions/${encodeURIComponent(session)}/files`, f);

/** Puts a file in Brine's machine, to attach to a chat message. */
export const addChatFile = (f: File) => upload("/api/v1/chat/files", f);

/**
 * The files in a paste or a drop. Text wins in a paste: copying from a
 * spreadsheet or a document puts a picture of it next to the text.
 */
export function filesIn(d: Pick<DataTransfer, "files" | "getData"> | null, drop = false): File[] {
  if (!d || d.files.length === 0) return [];
  if (!drop && d.getData("text/plain")) return [];
  return [...d.files];
}

/** Opens the system's file picker. */
export function pickFiles(): Promise<File[]> {
  return new Promise((resolve) => {
    const el = document.createElement("input");
    el.type = "file";
    el.multiple = true;
    el.onchange = () => resolve([...(el.files ?? [])]);
    el.oncancel = () => resolve([]);
    el.click();
  });
}
