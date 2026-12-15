import React from "react";
import { interpolate, spring, useCurrentFrame, useVideoConfig } from "remotion";
import { AnimatedCube, CLI_COLORS } from "../components/Cube";

export const OutroScene: React.FC = () => {
  const frame = useCurrentFrame();
  const { fps } = useVideoConfig();

  const orbSpring = spring({
    frame: frame - 6,
    fps,
    config: { damping: 17, stiffness: 125, mass: 0.85 },
  });
  const textSpring = spring({
    frame: frame - 26,
    fps,
    config: { damping: 18, stiffness: 135, mass: 0.8 },
  });
  const tagOpacity = interpolate(frame, [46, 68], [0, 1], { extrapolateLeft: "clamp", extrapolateRight: "clamp" });
  const tagY = interpolate(frame, [46, 68], [12, 0], { extrapolateLeft: "clamp", extrapolateRight: "clamp" });

  const footerOpacity = interpolate(frame, [74, 96], [0, 1], { extrapolateLeft: "clamp", extrapolateRight: "clamp" });

  const breathe = (Math.sin((frame / fps) * 1.6) + 1) / 2;

  return (
    <div
      className="v-stage v-horizon"
      style={{
        display: "flex",
        flexDirection: "column",
        alignItems: "center",
        justifyContent: "center",
        textAlign: "center",
      }}
    >
      {/* Ambient emerald halo */}
      <div
        style={{
          position: "absolute",
          width: 780,
          height: 780,
          borderRadius: "50%",
          background: `radial-gradient(circle, rgb(74 212 160 / ${(0.14 + breathe * 0.1).toFixed(3)}), transparent 65%)`,
          filter: "blur(42px)",
          pointerEvents: "none",
        }}
      />

      {/* Orb with BrineCube */}
      <div
        className="v-orb"
        style={{
          width: 186,
          height: 186,
          borderRadius: 48,
          opacity: interpolate(orbSpring, [0, 0.4, 1], [0, 1, 1]),
          transform: `scale(${interpolate(orbSpring, [0, 1], [0.88, 1])})`,
          boxShadow: `inset 0 1px 0 rgb(255 255 255 / 0.14), 0 36px 80px -22px rgb(74 212 160 / ${(0.22 + breathe * 0.16).toFixed(2)})`,
        }}
      >
        <AnimatedCube color={CLI_COLORS.brine} size={110} frame={frame} fps={fps} glintStart={42} floatPx={3.5} />
      </div>

      {/* Brand */}
      <div
        style={{
          marginTop: 36,
          opacity: interpolate(textSpring, [0, 0.4, 1], [0, 1, 1]),
          transform: `translateY(${interpolate(textSpring, [0, 1], [16, 0])}px)`,
        }}
      >
        <div
          style={{
            fontSize: 64,
            fontWeight: 600,
            letterSpacing: "-0.035em",
            color: "var(--t1)",
            lineHeight: 1.05,
          }}
        >
          <span style={{ fontWeight: 400, color: "var(--t3)" }}>saltbe </span>brine
        </div>
      </div>

      {/* Tagline */}
      <p
        style={{
          marginTop: 22,
          maxWidth: 820,
          fontSize: 32,
          fontWeight: 400,
          lineHeight: 1.35,
          letterSpacing: "-0.02em",
          color: "var(--t2)",
          opacity: tagOpacity,
          transform: `translateY(${tagY}px)`,
        }}
      >
        Run your AI agents in parallel.
        <br />
        <span style={{ color: "var(--t3)" }}>Review what changed. Ship faster.</span>
      </p>

      {/* Subtle footer pill */}
      <div
        className="v-mono"
        style={{
          marginTop: 44,
          display: "inline-flex",
          alignItems: "center",
          gap: 14,
          padding: "10px 22px",
          borderRadius: 999,
          background: "rgb(255 255 255 / 0.05)",
          border: "1px solid var(--line-2)",
          fontSize: 15,
          color: "var(--t3)",
          opacity: footerOpacity,
        }}
      >
        <span style={{ color: "var(--t1)" }}>brine.saltbe.com</span>
        <span>·</span>
        <span>Open source · Local-first</span>
      </div>
    </div>
  );
};
