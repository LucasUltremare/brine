import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

vi.stubGlobal("window", { addEventListener: () => {} });
const { GitHubAccounts } = await import("./accounts");

describe("GitHubAccounts", () => {
  const at = "2026-12-15T10:00:00Z";
  const render = (accounts: Parameters<typeof GitHubAccounts>[0]["accounts"]) =>
    renderToStaticMarkup(
      <GitHubAccounts accounts={accounts} onDefault={() => {}} onSignIn={() => {}} onDrop={() => {}} />,
    );
  it("shows one account without talk of a default", () => {
    const html = render([{ id: "github", login: "octo", default: true, connected_at: at }]);
    expect(html).toContain("@octo");
    expect(html).not.toContain("Default");
    expect(html).not.toContain("Make default");
  });
  it("marks the default and offers the others", () => {
    const html = render([
      { id: "github", login: "octo", default: true, connected_at: at },
      { id: "github-0a1b2c3d", login: "octo-work", default: false, connected_at: at },
    ]);
    expect(html.match(/Make default/g)).toHaveLength(1);
    expect(html).toContain("Default");
    expect(html).toContain('aria-label="Disconnect @octo-work"');
    expect(html).not.toContain("Same user as above");
  });
});
