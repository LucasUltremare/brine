import React from "react";
import { interpolate, spring } from "remotion";
import { cubeFaces } from "../../../ui/src/brand/color";

export const CLI_COLORS = {
  claude: "#ff944a",
  codex: "#82c5e6",
  gemini: "#a78bfa",
  antigravity: "#f58fb8",
  shell: "#94aacd",
  brine: "#ececee",
} as const;

export type CliKind = keyof typeof CLI_COLORS;

interface AnimatedCubeProps {
  color: string;
  size?: number;
  /** Current frame for assembly & glint animations (optional for static cubes). */
  frame?: number;
  fps?: number;
  /** Frame when 3-face assembly starts. If undefined, faces start assembled. */
  assembleStart?: number;
  /** Frame when sequential facet glint sweeps across top -> left -> right. */
  glintStart?: number;
  /** Optional subtle vertical float amplitude in px. */
  floatPx?: number;
}

/**
 * Isometric Brine/CLI cube reusing the exact `cubeFaces` geometry & lighting
 * from `ui/src/brand/cube.tsx` and `ui/src/brand/color.ts`, with frame-accurate
 * Remotion spring assembly and sequential facet glint.
 */
export const AnimatedCube: React.FC<AnimatedCubeProps> = ({
  color,
  size = 120,
  frame = 0,
  fps = 30,
  assembleStart,
  glintStart,
  floatPx = 0,
}) => {
  const { top, left, right } = cubeFaces(color);

  const faceSpring = (delayFrames: number) => {
    if (assembleStart === undefined) return 1;
    return spring({
      frame: frame - assembleStart - delayFrames,
      fps,
      config: { damping: 16, stiffness: 150, mass: 0.75 },
    });
  };

  const pTop = faceSpring(0);
  const pLeft = faceSpring(8);
  const pRight = faceSpring(16);

  const glintFor = (delayFrames: number) => {
    if (glintStart === undefined) return 1;
    const t = frame - glintStart - delayFrames;
    if (t < 0 || t > 18) return 1;
    return interpolate(t, [0, 7, 18], [1, 1.32, 1], {
      extrapolateLeft: "clamp",
      extrapolateRight: "clamp",
    });
  };

  const gTop = glintFor(0);
  const gLeft = glintFor(5);
  const gRight = glintFor(10);

  const dy = floatPx > 0 ? Math.sin((frame / fps) * 1.8) * floatPx : 0;

  return (
    <svg
      viewBox="0 0 100 100"
      width={size}
      height={size}
      style={{
        display: "block",
        overflow: "visible",
        transform: dy ? `translateY(${dy.toFixed(2)}px)` : undefined,
      }}
    >
      <g strokeLinejoin="round" strokeWidth={1.5} stroke="rgba(5,13,27,0.28)">
        <polygon
          data-face="top"
          points="50,7 87,28.5 50,50 13,28.5"
          fill={top}
          style={{
            opacity: interpolate(pTop, [0, 0.35, 1], [0, 1, 1]),
            transformBox: "fill-box",
            transformOrigin: "center",
            transform: `translateY(${interpolate(pTop, [0, 1], [-14, 0])}px) scale(${interpolate(pTop, [0, 1], [0.88, 1])})`,
            filter: gTop !== 1 ? `brightness(${gTop.toFixed(3)})` : undefined,
          }}
        />
        <polygon
          data-face="left"
          points="13,28.5 50,50 50,93 13,71.5"
          fill={left}
          style={{
            opacity: interpolate(pLeft, [0, 0.35, 1], [0, 1, 1]),
            transformBox: "fill-box",
            transformOrigin: "center",
            transform: `translate(${interpolate(pLeft, [0, 1], [-10, 0])}px, ${interpolate(pLeft, [0, 1], [8, 0])}px) scale(${interpolate(pLeft, [0, 1], [0.88, 1])})`,
            filter: gLeft !== 1 ? `brightness(${gLeft.toFixed(3)})` : undefined,
          }}
        />
        <polygon
          data-face="right"
          points="87,28.5 87,71.5 50,93 50,50"
          fill={right}
          style={{
            opacity: interpolate(pRight, [0, 0.35, 1], [0, 1, 1]),
            transformBox: "fill-box",
            transformOrigin: "center",
            transform: `translate(${interpolate(pRight, [0, 1], [10, 0])}px, ${interpolate(pRight, [0, 1], [8, 0])}px) scale(${interpolate(pRight, [0, 1], [0.88, 1])})`,
            filter: gRight !== 1 ? `brightness(${gRight.toFixed(3)})` : undefined,
          }}
        />
      </g>
    </svg>
  );
};
