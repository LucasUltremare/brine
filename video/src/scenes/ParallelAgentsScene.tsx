import React from "react";
import { interpolate, spring, useCurrentFrame, useVideoConfig } from "remotion";
import { AppFrame, SceneHeader, SessionCard, type SessionCardData } from "../components/BrineUI";

export const ParallelAgentsScene: React.FC = () => {
  const frame = useCurrentFrame();
  const { fps } = useVideoConfig();

  const wave = (offset: number, base: number, amp: number) =>
    base + Math.sin((frame + offset) / 14) * amp + Math.cos((frame + offset) / 23) * (amp * 0.4);

  const stage2 = frame >= 120;

  const cards: SessionCardData[] = [
    {
      name: "fix-auth-tests",
      cli: "claude",
      project: "acme-api",
      branch: "brine/fix-auth-tests",
      phase: "working",
      verb: stage2 ? "Running" : "Editing",
      detail: stage2 ? "go test ./internal/auth/... (18/18 pass)" : "internal/auth/refresh.go",
      cpu: wave(0, 62, 14),
      memPct: 38,
      memLabel: "512 MB",
      disk: "164 MB",
    },
    {
      name: "billing-refactor",
      cli: "codex",
      project: "acme-api",
      branch: "brine/billing-refactor",
      phase: "working",
      verb: stage2 ? "Testing" : "Refactoring",
      detail: stage2 ? "pnpm test billing/invoice.test.ts" : "internal/billing/prorate.ts",
      cpu: wave(18, 54, 16),
      memPct: 44,
      memLabel: "640 MB",
      disk: "210 MB",
    },
    {
      name: "docs-sync",
      cli: "gemini",
      project: "acme-api",
      branch: "brine/docs-sync",
      phase: "working",
      verb: stage2 ? "Writing" : "Scanning",
      detail: stage2 ? "docs/api-reference.md (+94 lines)" : "openapi/v2/endpoints.yaml",
      cpu: wave(35, 38, 12),
      memPct: 26,
      memLabel: "348 MB",
      disk: "118 MB",
    },
    {
      name: "ui-polish",
      cli: "antigravity",
      project: "acme-web",
      branch: "brine/ui-polish",
      phase: "working",
      verb: stage2 ? "Building" : "Updating",
      detail: stage2 ? "vite build · 0 warnings" : "ui/src/motion.css",
      cpu: wave(52, 48, 15),
      memPct: 34,
      memLabel: "476 MB",
      disk: "192 MB",
    },
  ];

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
          step="03 · PARALLEL EXECUTION"
          headline="Four agents working side by side. Zero conflicts."
          frame={frame}
        />
      </div>

      <AppFrame
        activeNav="live"
        title="Live sessions"
        subtitle="4 sessions · 4 live · working"
        liveSessions={cards.map((c) => ({ name: c.name, cli: c.cli, phase: c.phase }))}
        frame={frame}
        headerRight={
          <div style={{ display: "flex", gap: 8 }}>
            {[
              { label: "All", n: 4, active: false },
              { label: "Working", n: 4, active: true },
              { label: "Done", n: 0, active: false },
            ].map((p) => (
              <span
                key={p.label}
                style={{
                  display: "inline-flex",
                  alignItems: "center",
                  gap: 7,
                  height: 32,
                  padding: "0 14px",
                  borderRadius: 999,
                  fontSize: 13,
                  border: `1px solid ${p.active ? "rgb(255 255 255 / 0.22)" : "var(--line-2)"}`,
                  background: p.active ? "rgb(255 255 255 / 0.1)" : "transparent",
                  color: p.active ? "var(--t1)" : "var(--t3)",
                }}
              >
                {p.label}
                <span className="v-mono" style={{ fontSize: 12, color: "var(--t4)" }}>
                  {p.n}
                </span>
              </span>
            ))}
          </div>
        }
      >
        <div
          style={{
            display: "grid",
            gridTemplateColumns: "repeat(2, 1fr)",
            gap: 20,
            paddingTop: 10,
          }}
        >
          {cards.map((c, i) => {
            const delay = 8 + i * 10;
            const p = spring({
              frame: frame - delay,
              fps,
              config: { damping: 17, stiffness: 145, mass: 0.8 },
            });
            return (
              <div
                key={c.name}
                style={{
                  opacity: interpolate(p, [0, 0.35, 1], [0, 1, 1]),
                  transform: `translateY(${interpolate(p, [0, 1], [18, 0])}px)`,
                }}
              >
                <SessionCard data={c} frame={frame + i * 11} />
              </div>
            );
          })}
        </div>
      </AppFrame>
    </div>
  );
};
