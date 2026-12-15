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

/** This computer as the fit estimate sees it (localai.Machine), in bytes. */
export interface Machine {
  /** cuda, rocm, metal or cpu. */
  backend: string;
  cpu?: string;
  cores?: number;
  gpu?: string;
  ram_total_bytes: number;
  ram_available_bytes: number;
  vram_total_bytes: number;
  vram_free_bytes: number;
  gpu_budget_bytes: number;
}

/** An installed model as a local session sees it (localai.SessionModel). */
export interface SessionModel {
  name: string;
  size: number;
  details: { parameter_size?: string; quantization_level?: string; family?: string };
  /** It can call tools, which coding agents need. */
  tools: boolean;
}

/** GET /api/v1/local-ai/session-models. */
export interface SessionModels {
  /** Local sessions can start (Brine's endpoint for containers is on). */
  enabled: boolean;
  /** "loopback": refused, the container would reach the computer's whole localhost. */
  blocked?: "loopback";
  /** The context, in tokens, every local session gets. */
  context: number;
  models: SessionModel[];
  /** Why the models could not be listed (Ollama not running...). */
  error?: string;
}

/** The models that can run a session first; the others after, by name. */
export function splitSessionModels(ms: SessionModel[]): { usable: SessionModel[]; other: SessionModel[] } {
  return { usable: ms.filter((m) => m.tools), other: ms.filter((m) => !m.tools) };
}

/** GET /api/v1/local-ai/other: an OpenAI-compatible server (LM Studio, llama-server), listed only. */
export interface OtherRuntime {
  /** "" when none is set. */
  url: string;
  reachable: boolean;
  error?: string;
  models: { id: string; owned_by?: string }[];
}

/** GET /api/v1/local-ai/hardware (hwinfo.Report): the raw detection. */
export interface HardwareReport {
  os: string;
  arch: string;
  in_container: boolean;
  backend: string;
  warnings: string[];
  detected_at: string;
}

/** What Brine knows about a model before downloading it (localai.Facts). */
export interface ModelFacts {
  size_bytes: number;
  family?: string;
  params?: string;
  quant?: string;
  tools: boolean;
  layers?: number;
  context_max?: number;
  kv_bytes_per_token?: number;
  experts?: number;
  experts_used?: number;
}

export type Verdict = "good" | "tight" | "no" | "unknown";
export type FitWhy = "gpu" | "split" | "cpu" | "cpu_slow" | "memory" | "too_big" | "no_facts" | "no_detect";

/** How a model would run here (localai.Fit). */
export interface ModelFit {
  verdict: Verdict;
  why: FitWhy;
  need_bytes: number;
  context: number;
}

export type ModelKind = "coding" | "general" | "reasoning";

export interface CatalogModel {
  name: string;
  title: string;
  kind: ModelKind;
  facts: ModelFacts;
  fit: ModelFit;
  installed: boolean;
}

/** GET /api/v1/local-ai/catalog. */
export interface LocalCatalog {
  machine: Machine | null;
  machine_error?: string;
  context: number;
  checked: string;
  models: CatalogModel[];
}

/** POST /api/v1/local-ai/fit. */
export interface FitView {
  name: string;
  facts: ModelFacts;
  fit: ModelFit;
  source: "catalog" | "registry";
}

/** verdictLabel is the badge of an estimate. */
export function verdictLabel(v: Verdict): string {
  switch (v) {
    case "good":
      return "Runs well";
    case "tight":
      return "At the limit";
    case "no":
      return "Doesn't fit";
    default:
      return "Unknown";
  }
}

/** fitReason says why, in a sentence. */
export function fitReason(f: ModelFit): string {
  switch (f.why) {
    case "gpu":
      return "Fits in the graphics memory.";
    case "split":
      return "Only part fits in the graphics memory; the rest runs on the processor, slower.";
    case "cpu":
      return "Runs on the processor at a usable speed.";
    case "cpu_slow":
      return "Fits in memory, but on the processor it answers slowly.";
    case "memory":
      return "Needs nearly all of the free memory: close other apps first.";
    case "too_big":
      return "Needs more memory than this computer has.";
    case "no_facts":
      return "Its size is not known.";
    case "no_detect":
      return "This computer's hardware is not known yet.";
  }
}

/** backendLabel names how models run here. */
export function backendLabel(b: string): string {
  switch (b) {
    case "cuda":
      return "NVIDIA GPU (CUDA)";
    case "rocm":
      return "AMD GPU (ROCm)";
    case "metal":
      return "Apple GPU (Metal)";
    default:
      return "Processor only";
  }
}

const VERDICT_ORDER: Record<Verdict, number> = { good: 0, tight: 1, unknown: 2, no: 3 };

/** sortCatalog puts what runs well first, the biggest of each group first: within a group, bigger is better. */
export function sortCatalog(models: CatalogModel[]): CatalogModel[] {
  return [...models].sort(
    (a, b) =>
      VERDICT_ORDER[a.fit.verdict] - VERDICT_ORDER[b.fit.verdict] ||
      b.facts.size_bytes - a.facts.size_bytes ||
      a.name.localeCompare(b.name),
  );
}

/** contextLabel writes a context size the short way: 32768 is "32K". */
export function contextLabel(tokens: number): string {
  return tokens >= 1024 ? `${Math.round(tokens / 1024)}K` : String(tokens);
}

/**
 * memoryLabel writes memory as computers label it (a "36 GB" Mac has 36 GiB).
 * Download sizes keep formatBytes, as the Ollama library shows them.
 */
export function memoryLabel(bytes: number): string {
  const gb = bytes / 1024 ** 3;
  return gb >= 10 ? `${Math.round(gb)} GB` : `${gb.toFixed(1)} GB`;
}
