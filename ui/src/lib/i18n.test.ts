import { describe, expect, it } from "vitest";
import { loadTexts, t } from "./i18n";

describe("loadTexts", () => {
  it("shows English until a language's texts load, then that language", async () => {
    expect(t("Cancel")).toBe("Cancel");
    expect(await loadTexts("en")).toBe("en");
    expect(t("Cancel")).toBe("Cancel");
    expect(await loadTexts("fr")).toBe("fr");
    expect(t("Cancel")).toBe("Annuler");
    expect(t("{0} files", 3)).toBe("3 fichiers");
    expect(await loadTexts("es")).toBe("es");
    expect(t("Cancel")).toBe("Cancelar");
  });
});
