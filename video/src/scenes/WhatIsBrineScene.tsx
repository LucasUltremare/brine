import React from "react";
import { interpolate, spring, useCurrentFrame, useVideoConfig } from "remotion";
import { AnimatedCube, CLI_COLORS, type CliKind } from "../components/Cube";
import { SvgIcon } from "../components/BrineUI";

const CLIS: Array<{
  id: CliKind;
  name: string;
  vendor: string;
  container: string;
  branch: string;
}> = [
  {
    id: "claude",
    name: "Claude Code",
    vendor: "Anthropic",
    container: "brine-ctr-01",
    branch: "brine/fix-auth-tests",
  },
  {
    id: "codex",
    name: "Codex",
    vendor: "OpenAI",
    container: "brine-ctr-02",
    branch: "brine/billing-refactor",
  },
  {
    id: "gemini",
    name: "Gemini CLI",
    vendor: "Google",
    container: "brine-ctr-03",
    branch: "brine/docs-sync",
  },
  {
    id: "antigravity",
    name: "Antigravity",
    vendor: "Google DeepMind",
    container: "brine-ctr-04",
    branch: "brine/ui-polish",
  },
];

export const WhatIsBrineScene: React.FC = () => {
  const frame = useCurrentFrame();
  const { fps } = useVideoConfig();

  const titleOp = interpolate(frame, [0, 18], [0, 1], { extrapolateLeft: "clamp", extrapolateRight: "clamp" });
  const titleY = interpolate(frame, [0, 18], [14, 0], { extrapolateLeft: "clamp", extrapolateRight: "clamp" });

  const pillOp = interpolate(frame, [130, 152], [0, 1], { extrapolateLeft: "clamp", extrapolateRight: "clamp" });
  const pillY = interpolate(frame, [130, 152], [12, 0], { extrapolateLeft: "clamp", extrapolateRight: "clamp" });

  return (
    <div
      className="v-stage"
      style={{
        display: "flex",
        flexDirection: "column",
        alignItems: "center",
        justifyContent: "center",
        padding: "0 110px",
      }}
    >
      {/* Top ambient tint */}
      <div
        style={{
          position: "absolute",
          top: -260,
          width: 1100,
          height: 520,
          borderRadius: "50%",
          background: "radial-gradient(circle, rgb(74 212 160 / 0.1), transparent 70%)",
          pointerEvents: "none",
        }}
      />

      {/* Headline */}
      <div
        style={{
          textAlign: "center",
          opacity: titleOp,
          transform: `translateY(${titleY}px)`,
          marginBottom: 64,
        }}
      >
        <div
          className="v-mono"
          style={{
            display: "inline-block",
            padding: "6px 14px",
            borderRadius: 999,
            fontSize: 13,
            fontWeight: 600,
            letterSpacing: "0.08em",
            textTransform: "uppercase",
            color: "var(--green)",
            background: "rgb(74 212 160 / 0.1)",
            border: "1px solid rgb(74 212 160 / 0.25)",
            marginBottom: 20,
          }}
        >
          What is Brine
        </div>
        <h2
          style={{
            fontSize: 60,
            fontWeight: 600,
            letterSpacing: "-0.03em",
            lineHeight: 1.1,
            color: "var(--t1)",
          }}
        >
          Every AI CLI. Its own isolated machine.
        </h2>
        <p style={{ fontSize: 24, color: "var(--t3)", marginTop: 16 }}>
          Each session runs in a dedicated container with its own git clone &amp; branch.
        </p>
      </div>

      {/* 4 CLI cards */}
      <div
        style={{
          display: "grid",
          gridTemplateColumns: "repeat(4, 1fr)",
          gap: 24,
          width: "100%",
        }}
      >
        {CLIS.map((cli, idx) => {
          const delay = 22 + idx * 14;
          const p = spring({
            frame: frame - delay,
            fps,
            config: { damping: 16, stiffness: 135, mass: 0.8 },
          });
          const badgeOp = interpolate(frame, [delay + 34, delay + 52], [0, 1], {
            extrapolateLeft: "clamp",
            extrapolateRight: "clamp",
          });
          const color = CLI_COLORS[cli.id];

          return (
            <div
              key={cli.id}
              className="v-card"
              style={{
                position: "relative",
                padding: "30px 26px 26px",
                display: "flex",
                flexDirection: "column",
                gap: 18,
                overflow: "hidden",
                opacity: interpolate(p, [0, 0.35, 1], [0, 1, 1]),
                transform: `translateY(${interpolate(p, [0, 1], [28, 0])}px) scale(${interpolate(p, [0, 1], [0.96, 1])})`,
              }}
            >
              {/* Top CLI accent hairline */}
              <div
                style={{
                  position: "absolute",
                  top: 0,
                  left: 24,
                  right: 24,
                  height: 3,
                  borderRadius: "0 0 3px 3px",
                  background: color,
                }}
              />

              <div style={{ display: "flex", alignItems: "center", gap: 16 }}>
                <AnimatedCube
                  color={color}
                  size={62}
                  frame={frame}
                  fps={fps}
                  assembleStart={delay + 4}
                  glintStart={delay + 48}
                />
                <div>
                  <div style={{ fontSize: 22, fontWeight: 600, color: "var(--t1)", letterSpacing: "-0.02em" }}>
                    {cli.name}
                  </div>
                  <div style={{ fontSize: 14, color: "var(--t4)", marginTop: 2 }}>{cli.vendor}</div>
                </div>
              </div>

              {/* Isolation details */}
              <div
                style={{
                  display: "flex",
                  flexDirection: "column",
                  gap: 10,
                  paddingTop: 14,
                  borderTop: "1px solid var(--line)",
                  opacity: badgeOp,
                }}
              >
                <div
                  className="v-mono"
                  style={{
                    display: "flex",
                    alignItems: "center",
                    gap: 8,
                    padding: "8px 11px",
                    borderRadius: 10,
                    background: "var(--sink)",
                    fontSize: 13,
                    color: "var(--t2)",
                  }}
                >
                  <SvgIcon name="box" size={14} color={color} />
                  <span>{cli.container}</span>
                  <span style={{ marginLeft: "auto", fontSize: 11, color: "var(--t4)" }}>container</span>
                </div>
                <div
                  className="v-mono"
                  style={{
                    display: "flex",
                    alignItems: "center",
                    gap: 8,
                    padding: "8px 11px",
                    borderRadius: 10,
                    background: "var(--sink)",
                    fontSize: 13,
                    color: "var(--t2)",
                  }}
                >
                  <SvgIcon name="branch" size={14} color="var(--green)" />
                  <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                    {cli.branch}
                  </span>
                </div>
              </div>
            </div>
          );
        })}
      </div>

      {/* Bottom guarantee strip */}
      <div
        className="v-mono"
        style={{
          marginTop: 52,
          display: "inline-flex",
          alignItems: "center",
          gap: 28,
          padding: "13px 28px",
          borderRadius: 999,
          background: "rgb(255 255 255 / 0.04)",
          border: "1px solid var(--line-2)",
          fontSize: 15,
          color: "var(--t2)",
          opacity: pillOp,
          transform: `translateY(${pillY}px)`,
        }}
      >
        <span>Zero shared working tree</span>
        <span style={{ color: "var(--t4)" }}>·</span>
        <span>Zero branch collisions</span>
        <span style={{ color: "var(--t4)" }}>·</span>
        <span>Reachable from browser, phone or CLI</span>
      </div>
    </div>
  );
};
