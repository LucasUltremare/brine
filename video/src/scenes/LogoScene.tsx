import React from "react";
import { interpolate, spring, useCurrentFrame, useVideoConfig } from "remotion";
import { AnimatedCube, CLI_COLORS } from "../components/Cube";

export const LogoScene: React.FC<{ subtitle?: string }> = ({ subtitle }) => {
  const frame = useCurrentFrame();
  const { fps } = useVideoConfig();

  const orbScale = spring({
    frame: frame - 4,
    fps,
    config: { damping: 18, stiffness: 120, mass: 0.9 },
  });

  const wordSpring = spring({
    frame: frame - 54,
    fps,
    config: { damping: 18, stiffness: 140, mass: 0.8 },
  });

  const subOpacity = interpolate(frame, [74, 94], [0, 1], {
    extrapolateLeft: "clamp",
    extrapolateRight: "clamp",
  });
  const subY = interpolate(frame, [74, 94], [10, 0], {
    extrapolateLeft: "clamp",
    extrapolateRight: "clamp",
  });

  const glowIntensity = interpolate(frame, [42, 68, 120], [0.12, 0.34, 0.24], {
    extrapolateLeft: "clamp",
    extrapolateRight: "clamp",
  });

  return (
    <div
      className="v-stage v-horizon"
      style={{
        display: "flex",
        flexDirection: "column",
        alignItems: "center",
        justifyContent: "center",
      }}
    >
      {/* Subtle radial aura */}
      <div
        style={{
          position: "absolute",
          width: 720,
          height: 720,
          borderRadius: "50%",
          background: `radial-gradient(circle, rgb(74 212 160 / ${glowIntensity.toFixed(3)}), transparent 65%)`,
          filter: "blur(36px)",
          pointerEvents: "none",
        }}
      />

      {/* Orb + 3-face assembling BrineCube */}
      <div
        className="v-orb"
        style={{
          width: 224,
          height: 224,
          borderRadius: 56,
          transform: `scale(${interpolate(orbScale, [0, 1], [0.88, 1])})`,
          opacity: interpolate(orbScale, [0, 0.4, 1], [0, 1, 1]),
          boxShadow: `inset 0 1px 0 rgb(255 255 255 / 0.14), 0 40px 90px -24px rgb(74 212 160 / ${(glowIntensity * 1.1).toFixed(2)})`,
        }}
      >
        <AnimatedCube
          color={CLI_COLORS.brine}
          size={134}
          frame={frame}
          fps={fps}
          assembleStart={10}
          glintStart={50}
          floatPx={3}
        />
      </div>

      {/* Wordmark */}
      <div
        style={{
          marginTop: 42,
          display: "flex",
          flexDirection: "column",
          alignItems: "center",
          opacity: interpolate(wordSpring, [0, 0.4, 1], [0, 1, 1]),
          transform: `translateY(${interpolate(wordSpring, [0, 1], [18, 0])}px)`,
        }}
      >
        <div
          className="v-mono"
          style={{
            fontSize: 16,
            fontWeight: 500,
            letterSpacing: "0.28em",
            textTransform: "uppercase",
            color: "var(--t4)",
            marginBottom: 8,
          }}
        >
          saltbe
        </div>
        <div
          style={{
            fontSize: 82,
            fontWeight: 600,
            letterSpacing: "-0.035em",
            lineHeight: 1,
            color: "var(--t1)",
          }}
        >
          Brine
        </div>
      </div>

      {subtitle && (
        <p
          style={{
            marginTop: 22,
            fontSize: 24,
            fontWeight: 400,
            color: "var(--t3)",
            letterSpacing: "-0.01em",
            opacity: subOpacity,
            transform: `translateY(${subY}px)`,
          }}
        >
          {subtitle}
        </p>
      )}
    </div>
  );
};
