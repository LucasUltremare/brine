import React from "react";
import { interpolate, spring, useCurrentFrame, useVideoConfig } from "remotion";
import { AppFrame, SceneHeader, SessionCard, SvgIcon, type SessionCardData } from "../components/BrineUI";

export const ReviewPublishScene: React.FC = () => {
  const frame = useCurrentFrame();
  const { fps } = useVideoConfig();

  // Timeline:
  // 0–68: Sessions flip to "Done", showing diff summaries & "Open PR" buttons
  // 68–84: Highlight "Open PR" on fix-auth-tests -> PR modal opens at 84
  // 166–176: Press "Create pull request"
  // 178+: Modal shows "Pull request #412 opened" + closes at 222, card shows green PR #412 badge
  const modalOpen = frame >= 84 && frame < 226;
  const prCreated = frame >= 176;

  const modalIn = spring({
    frame: frame - 84,
    fps,
    config: { damping: 18, stiffness: 155, mass: 0.8 },
  });
  const modalOut = spring({
    frame: frame - 216,
    fps,
    config: { damping: 20, stiffness: 180 },
  });

  const modalOpacity =
    frame < 84
      ? 0
      : frame >= 216
        ? interpolate(modalOut, [0, 1], [1, 0])
        : interpolate(modalIn, [0, 0.4, 1], [0, 1, 1]);
  const modalScale = frame >= 216 ? interpolate(modalOut, [0, 1], [1, 0.96]) : interpolate(modalIn, [0, 1], [0.95, 1]);

  const pressingCreate = frame >= 166 && frame <= 174;

  const cards: SessionCardData[] = [
    {
      name: "fix-auth-tests",
      cli: "claude",
      project: "acme-api",
      branch: "brine/fix-auth-tests",
      phase: "done",
      verb: "",
      detail: "",
      cpu: 1,
      memPct: 24,
      memLabel: "320 MB",
      disk: "168 MB",
      diff: { files: 4, add: 182, del: 41, commits: 2 },
      prBadge: frame >= 216 ? "PR #412" : undefined,
    },
    {
      name: "billing-refactor",
      cli: "codex",
      project: "acme-api",
      branch: "brine/billing-refactor",
      phase: frame >= 24 ? "done" : "working",
      verb: "Testing",
      detail: "all 42 billing specs passed",
      cpu: frame >= 24 ? 1 : 46,
      memPct: 36,
      memLabel: "490 MB",
      disk: "212 MB",
      diff: { files: 7, add: 314, del: 129, commits: 3 },
    },
    {
      name: "docs-sync",
      cli: "gemini",
      project: "acme-api",
      branch: "brine/docs-sync",
      phase: frame >= 44 ? "done" : "working",
      verb: "Writing",
      detail: "docs/api-reference.md",
      cpu: frame >= 44 ? 0 : 28,
      memPct: 20,
      memLabel: "270 MB",
      disk: "120 MB",
      diff: { files: 3, add: 94, del: 12, commits: 1 },
    },
    {
      name: "ui-polish",
      cli: "antigravity",
      project: "acme-web",
      branch: "brine/ui-polish",
      phase: frame >= 58 ? "done" : "working",
      verb: "Building",
      detail: "vite build · ready",
      cpu: frame >= 58 ? 0 : 35,
      memPct: 28,
      memLabel: "390 MB",
      disk: "194 MB",
      diff: { files: 6, add: 246, del: 88, commits: 2 },
    },
  ];

  const doneCount = cards.filter((c) => c.phase === "done").length;

  return (
    <div
      className="v-stage"
      style={{
        display: "flex",
        flexDirection: "column",
        alignItems: "center",
        justifyContent: "center",
        padding: "36px 120px",
      }}
    >
      <div style={{ width: 1680 }}>
        <SceneHeader
          step="04 · REVIEW & PUBLISH"
          headline="Review every diff. Publish branches & open PRs in one click."
          frame={frame}
        />
      </div>

      <AppFrame
        activeNav="all"
        title="All sessions"
        subtitle={`4 sessions · ${doneCount} ready to publish`}
        liveSessions={cards.map((c) => ({ name: c.name, cli: c.cli, phase: c.phase }))}
        frame={frame}
      >
        <div style={{ display: "grid", gridTemplateColumns: "repeat(2, 1fr)", gap: 20, paddingTop: 10 }}>
          {cards.map((c, idx) => (
            <SessionCard key={c.name} data={c} frame={frame} highlightPR={idx === 0 && frame >= 64 && frame < 86} />
          ))}
        </div>

        {/* Pull Request Modal */}
        {modalOpen && modalOpacity > 0.01 && (
          <div
            style={{
              position: "absolute",
              inset: 0,
              display: "flex",
              alignItems: "center",
              justifyContent: "center",
              background: `rgb(0 0 0 / ${(0.6 * modalOpacity).toFixed(3)})`,
              borderRadius: 16,
            }}
          >
            <div
              className="v-glass"
              style={{
                width: 620,
                padding: "28px 32px 30px",
                opacity: modalOpacity,
                transform: `scale(${modalScale})`,
              }}
            >
              <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", marginBottom: 20 }}>
                <div style={{ fontSize: 21, fontWeight: 500, color: "var(--t1)" }}>Open pull request</div>
                <span
                  className="v-mono"
                  style={{
                    display: "inline-flex",
                    alignItems: "center",
                    gap: 6,
                    padding: "4px 10px",
                    borderRadius: 8,
                    background: "var(--sink)",
                    fontSize: 12.5,
                    color: "var(--t2)",
                  }}
                >
                  <SvgIcon name="branch" size={13} color="var(--green)" />
                  brine/fix-auth-tests → main
                </span>
              </div>

              {/* PR title */}
              <div
                style={{
                  padding: "13px 16px",
                  borderRadius: 12,
                  background: "rgb(255 255 255 / 0.05)",
                  border: "1px solid var(--line)",
                  fontSize: 16,
                  fontWeight: 500,
                  color: "var(--t1)",
                  marginBottom: 14,
                }}
              >
                Fix token refresh race condition &amp; stabilize auth tests
              </div>

              {/* Diff summary */}
              <div
                className="v-mono"
                style={{
                  padding: "14px 16px",
                  borderRadius: 12,
                  background: "var(--term-bg)",
                  border: "1px solid var(--line)",
                  fontSize: 13,
                  lineHeight: 1.7,
                  color: "var(--t2)",
                  marginBottom: 22,
                }}
              >
                <div style={{ display: "flex", justifyContent: "space-between" }}>
                  <span>internal/auth/refresh.go</span>
                  <span>
                    <span style={{ color: "var(--green)" }}>+84</span>{" "}
                    <span style={{ color: "var(--danger)" }}>−27</span>
                  </span>
                </div>
                <div style={{ display: "flex", justifyContent: "space-between" }}>
                  <span>internal/auth/token_test.go</span>
                  <span>
                    <span style={{ color: "var(--green)" }}>+98</span>{" "}
                    <span style={{ color: "var(--danger)" }}>−14</span>
                  </span>
                </div>
                <div style={{ marginTop: 6, color: "var(--t4)", fontSize: 12 }}>
                  4 files changed · 2 commits · all tests green
                </div>
              </div>

              {/* Action button / Published state */}
              {prCreated ? (
                <div
                  style={{
                    height: 48,
                    borderRadius: 999,
                    background: "rgb(74 212 160 / 0.16)",
                    border: "1px solid rgb(74 212 160 / 0.45)",
                    color: "var(--green)",
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "center",
                    gap: 10,
                    fontSize: 15.5,
                    fontWeight: 600,
                  }}
                >
                  <SvgIcon name="check" size={18} color="var(--green)" />
                  <span>Pull request #412 published on GitHub</span>
                </div>
              ) : (
                <div
                  style={{
                    height: 48,
                    borderRadius: 999,
                    background: "var(--primary)",
                    color: "var(--on-primary)",
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "center",
                    gap: 8,
                    fontSize: 15.5,
                    fontWeight: 600,
                    transform: pressingCreate ? "scale(0.97)" : "scale(1)",
                    boxShadow: pressingCreate ? "0 0 0 4px rgb(255 255 255 / 0.16)" : "none",
                  }}
                >
                  <SvgIcon name="upload" size={16} color="var(--on-primary)" />
                  <span>Publish branch &amp; open pull request</span>
                </div>
              )}
            </div>
          </div>
        )}
      </AppFrame>
    </div>
  );
};
