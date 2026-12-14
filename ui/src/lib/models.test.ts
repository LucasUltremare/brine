import { describe, expect, it } from "vitest";
import { modelLabel } from "./models";

describe("modelLabel", () => {
  it("names the CLI's own choice and capitalizes aliases", () => {
    expect(modelLabel("default")).toBe("CLI default");
    expect(modelLabel("opus")).toBe("Opus");
    expect(modelLabel("sonnet")).toBe("Sonnet");
  });
});
