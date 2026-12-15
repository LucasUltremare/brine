import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";
import type { CatalogModel, LocalCatalog, ModelPull } from "../lib/local-ai";

vi.stubGlobal("window", { addEventListener: () => {} });
const { HardwareCard, LocalModelChoice, RecommendedCard } = await import("./local-ai");

const GB = 1024 ** 3;
const model = (
  name: string,
  verdict: CatalogModel["fit"]["verdict"],
  extra: Partial<CatalogModel> = {},
): CatalogModel => ({
  name,
  title: name.toUpperCase(),
  kind: "coding",
  installed: false,
  facts: { size_bytes: 9 * GB, params: "14.8B", quant: "Q4_K_M", tools: true },
  fit: {
    verdict,
    why: verdict === "good" ? "gpu" : verdict === "tight" ? "split" : "too_big",
    need_bytes: 15 * GB,
    context: 32768,
  },
  ...extra,
});
const catalog = (over: Partial<LocalCatalog> = {}): LocalCatalog => ({
  machine: {
    backend: "metal",
    gpu: "Apple M3 Pro",
    ram_total_bytes: 36 * GB,
    ram_available_bytes: 20 * GB,
    vram_total_bytes: 36 * GB,
    vram_free_bytes: 0,
    gpu_budget_bytes: 24 * GB,
  },
  context: 32768,
  checked: "2026-12-15",
  models: [model("a:1", "no"), model("b:1", "good", { installed: true }), model("c:1", "tight"), model("d:1", "good")],
  ...over,
});

describe("HardwareCard", () => {
  it("shows the GPU's share of a Mac's memory", () => {
    const html = renderToStaticMarkup(<HardwareCard catalog={catalog()} />);
    expect(html).toContain("Apple GPU (Metal)");
    expect(html).toContain("Apple M3 Pro");
    expect(html).toContain(">24 GB<");
    expect(html).toContain(">36 GB<");
    expect(html).toContain("The share of memory macOS lets the GPU use");
  });
  it("shows the detection's warnings and a way to detect again", () => {
    const hardware = {
      os: "linux",
      arch: "amd64",
      in_container: true,
      backend: "cpu",
      warnings: ["AMD GPU found but the ROCm kernel driver (/dev/kfd) is not available"],
      detected_at: "",
    };
    const html = renderToStaticMarkup(<HardwareCard catalog={catalog()} hardware={hardware} onDetect={() => {}} />);
    expect(html).toContain("/dev/kfd");
    expect(html).toContain("inside a container");
    expect(html).toContain("Detect again");
  });
  it("says when the hardware is not known", () => {
    const html = renderToStaticMarkup(
      <HardwareCard catalog={catalog({ machine: null, machine_error: "no detector" })} />,
    );
    expect(html).toContain("could not read");
    expect(html).toContain("no detector");
  });
});

describe("RecommendedCard", () => {
  it("lists what runs well first, with badges and install buttons", () => {
    const pulls: ModelPull[] = [
      { name: "c:1", state: "pulling", completed: 1, total: 2, started_at: "", updated_at: "" },
    ];
    const html = renderToStaticMarkup(
      <RecommendedCard catalog={catalog()} pulls={pulls} canInstall onInstall={() => {}} />,
    );
    const order = ["B:1", "D:1", "C:1", "A:1"].map((t) => html.indexOf(`>${t}<`));
    expect(order).toEqual([...order].sort((x, y) => x - y));
    expect(html).toContain("Runs well");
    expect(html).toContain("At the limit");
    expect(html).toContain("Doesn&#x27;t fit");
    expect(html).toContain("Installed"); // b:1
    expect(html).toContain("Downloading"); // c:1
    expect(html).toContain('aria-label="Install d:1"');
    // What does not fit cannot be installed from the list.
    expect(html).toMatch(/disabled=""[^>]*aria-label="Install a:1"/);
  });
});

describe("LocalModelChoice", () => {
  const m = (name: string, tools: boolean) => ({ name, size: 9 * GB, details: { parameter_size: "14B" }, tools });
  const render = (data: Parameters<typeof LocalModelChoice>[0]["data"]) =>
    renderToStaticMarkup(
      <LocalModelChoice
        data={data}
        failed={null}
        value="qwen3:14b"
        onChange={() => {}}
        onSettings={() => {}}
        purpose="session"
      />,
    );
  it("offers only models that can call tools, and says which are left out", () => {
    const html = render({ enabled: true, context: 32768, models: [m("qwen3:14b", true), m("gemma3:4b", false)] });
    expect(html).toContain("Beta");
    expect(html).toContain("Experimental");
    expect(html).toMatch(/<option[^>]*value="qwen3:14b"/);
    expect(html).not.toMatch(/<option[^>]*value="gemma3:4b"/);
    expect(html).toContain("cannot call tools");
    expect(html).toContain("gemma3:4b");
  });
  it("says when no model can be used", () => {
    expect(render({ enabled: true, context: 32768, models: [m("gemma3:4b", false)] })).toContain("No installed model");
    expect(render({ enabled: false, context: 32768, models: [] })).toContain("--mcp-listen off");
    expect(render({ enabled: false, blocked: "loopback", context: 32768, models: [] })).toContain("slirp4netns");
    expect(render({ enabled: true, context: 32768, models: [], error: "connection refused" })).toContain(
      "connection refused",
    );
  });
});

describe("LocalChatNote", () => {
  it("marks a local conversation as an experimental beta", async () => {
    const { LocalChatNote } = await import("../pages/brine");
    const html = renderToStaticMarkup(<LocalChatNote model="qwen3:14b" />);
    expect(html).toContain("Beta");
    expect(html).toContain("Experimental");
    expect(html).toContain("qwen3:14b");
  });
});

describe("OtherRuntimeView", () => {
  it("lists an OpenAI-compatible server's models, read-only", async () => {
    const { OtherRuntimeView } = await import("./local-ai");
    const other = { url: "http://127.0.0.1:1234", reachable: true, models: [{ id: "qwen2.5-coder-14b" }] };
    const html = renderToStaticMarkup(
      <OtherRuntimeView other={other} url={other.url} onUrl={() => {}} onSave={() => {}} onCheck={() => {}} readOnly />,
    );
    expect(html).toContain("Beta");
    expect(html).toContain("qwen2.5-coder-14b");
    expect(html).toContain("1 model");
    expect(html).not.toContain("Install");
  });
});
