// Local AI (beta): models run by Ollama on the Brine computer
// (internal/localai). The pure parts of the Settings tab live here.

/** One installed model (Ollama's /api/tags). */
export interface LocalModel {
  name: string;
  size: number;
  digest?: string;
  modified_at?: string;
  details: { format?: string; family?: string; parameter_size?: string; quantization_level?: string };
}

/** A model held in memory now (Ollama's /api/ps). */
export interface LoadedModel {
  name: string;
  size: number;
  size_vram: number;
  expires_at?: string;
}

export type PullState = "queued" | "pulling" | "done" | "failed" | "canceled";

/** One download (localai.PullStatus), also the data of a localai.pull event. */
export interface ModelPull {
  name: string;
  state: PullState;
  status?: string;
  completed: number;
  total: number;
  error?: string;
  started_at: string;
  updated_at: string;
}

/** GET /api/v1/local-ai. */
export interface LocalAIStatus {
  runtime: "ollama";
  url: string;
  default_url: string;
  reachable: boolean;
  version?: string;
  error?: string;
  models: LocalModel[];
  loaded: LoadedModel[];
  pulls: ModelPull[];
}

// Same rule as localai.NormalizeName: optional registry and namespace parts,
// the model, an optional tag.
const NAME_RE = /^[A-Za-z0-9][A-Za-z0-9._-]*(\/[A-Za-z0-9][A-Za-z0-9._-]*){0,3}(:[A-Za-z0-9_][A-Za-z0-9._-]{0,127})?$/;

/**
 * modelName checks what was typed in "Install a model" and gives it the
 * tag Ollama would ("qwen3" is "qwen3:latest"). null: not a model name.
 */
export function modelName(s: string): string | null {
  const v = s.trim();
  if (!v || v.length > 200 || v.includes("..") || !NAME_RE.test(v)) return null;
  return v.slice(v.lastIndexOf("/") + 1).includes(":") ? v : `${v}:latest`;
}

/** Whether a download is still waiting or running. */
export function pullActive(p: ModelPull): boolean {
  return p.state === "queued" || p.state === "pulling";
}

/** pullPercent is how far a download is, 0 to 100, or null while unknown. */
export function pullPercent(p: ModelPull): number | null {
  if (p.state === "done") return 100;
  if (p.total <= 0) return null;
  return Math.min(100, Math.floor((100 * p.completed) / p.total));
}

/** pullStep says what a download is doing, in words. */
export function pullStep(p: ModelPull): string {
  switch (p.state) {
    case "queued":
      return "Waiting";
    case "done":
      return "Installed";
    case "canceled":
      return "Canceled";
    case "failed":
      return p.error ? `Failed: ${p.error}` : "Failed";
  }
  const s = p.status ?? "";
  if (s === "pulling manifest" || s === "") return "Starting";
  if (s.startsWith("pulling ")) return "Downloading";
  if (s.startsWith("verifying")) return "Checking the download";
  if (s.startsWith("writing") || s === "success") return "Finishing";
  return s;
}

/** mergePull puts a download's newest state into the list, keeping its place. */
export function mergePull(list: ModelPull[], p: ModelPull): ModelPull[] {
  const i = list.findIndex((x) => x.name === p.name);
  const old = list[i];
  if (!old) return [...list, p];
  // Events can arrive after a fresher snapshot: keep the newer one.
  if (old.updated_at > p.updated_at && old.started_at === p.started_at) return list;
  return list.map((x, j) => (j === i ? p : x));
}
