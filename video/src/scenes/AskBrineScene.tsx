import React from "react";
import { interpolate, spring, useCurrentFrame, useVideoConfig } from "remotion";
import { AnimatedCube, CLI_COLORS } from "../components/Cube";
import { AppFrame, SceneHeader, SvgIcon } from "../components/BrineUI";

const PROMPT =
  "Start Claude on fix-auth-tests, Codex on billing-refactor, and Gemini on docs-sync — run them in parallel.";
const REPLY =
  "All three sessions are live on isolated branches. I'll watch their progress and let you know when they're ready to review.";

const TOOLS = [
  { label: "Started a session", subject: "fix-auth-tests", start: 82, done: 112 },
  { label: "Started a session", subject: "billing-refactor", start: 102, done: 132 },
  { label: "Started a session", subject: "docs-sync", start: 122, done: 152 },
];

export const AskBrineScene: React.FC = () => {
  const frame = useCurrentFrame();
  const { fps } = useVideoConfig();

  // Timeline:
  // 0–52: User types prompt in composer
  // 54–60: Send button press
  // 62: User bubble pops up smoothly
  // 70: Brine reply enters with pulsing avatar
  // 82–152: 3 ToolCards appear & transition from spinner -> green checkmark
  // 156–220: Brine streams reply text with blinking green caret
  const sent = frame >= 60;
  const typedChars = Math.floor(
    interpolate(frame, [6, 52], [0, PROMPT.length], { extrapolateLeft: "clamp", extrapolateRight: "clamp" }),
  );
  const composerText = sent ? "" : PROMPT.slice(0, typedChars);

  const userBubble = spring({
    frame: frame - 60,
    fps,
    config: { damping: 17, stiffness: 160, mass: 0.75 },
  });
  const replyEnter = spring({
    frame: frame - 72,
    fps,
    config: { damping: 18, stiffness: 150, mass: 0.8 },
  });

  const replyChars = Math.floor(
    interpolate(frame, [156, 224], [0, REPLY.length], { extrapolateLeft: "clamp", extrapolateRight: "clamp" }),
  );
  const replyText = REPLY.slice(0, replyChars);
  const streaming = frame >= 156 && frame < 228;
  const busy = frame >= 70 && frame < 228;

  const pulse = (Math.sin((frame / 30) * Math.PI * 1.8) + 1) / 2;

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
        <SceneHeader step="02 · ASK BRINE" headline="Delegate tasks from one conductor chat." frame={frame} />
      </div>

      <AppFrame
        activeNav="chat"
        title="Ask Brine"
        subtitle="Your sessions' conductor · acts only through Brine's tools"
        liveSessions={[
          ...(frame >= 112 ? [{ name: "fix-auth-tests", cli: "claude" as const, phase: "working" as const }] : []),
          ...(frame >= 132 ? [{ name: "billing-refactor", cli: "codex" as const, phase: "working" as const }] : []),
          ...(frame >= 152 ? [{ name: "docs-sync", cli: "gemini" as const, phase: "working" as const }] : []),
        ]}
        frame={frame}
      >
        <div
          style={{
            height: "100%",
            borderRadius: 20,
            background: "radial-gradient(110% 55% at 50% -10%, rgb(74 212 160 / 0.08), transparent 60%), var(--panel)",
            border: "1px solid var(--line)",
            display: "flex",
            flexDirection: "column",
            padding: "28px 90px 24px",
            justifyContent: "space-between",
          }}
        >
          {/* Messages area */}
          <div style={{ display: "flex", flexDirection: "column", gap: 26, flex: 1 }}>
            {/* User message bubble */}
            {sent && (
              <div style={{ display: "flex", justifyContent: "flex-end" }}>
                <div
                  style={{
                    maxWidth: "74%",
                    padding: "16px 20px",
                    borderRadius: "24px 24px 8px 24px",
                    background: "var(--raised)",
                    border: "1px solid var(--line)",
                    boxShadow: "var(--edge)",
                    color: "var(--t1)",
                    fontSize: 18,
                    lineHeight: 1.5,
                    transformOrigin: "bottom right",
                    opacity: interpolate(userBubble, [0, 0.35, 1], [0, 1, 1]),
                    transform: `translateY(${interpolate(userBubble, [0, 1], [12, 0])}px) scale(${interpolate(userBubble, [0, 1], [0.97, 1])})`,
                  }}
                >
                  {PROMPT}
                </div>
              </div>
            )}

            {/* Brine reply */}
            {frame >= 72 && (
              <div
                style={{
                  display: "flex",
                  gap: 16,
                  alignItems: "flex-start",
                  opacity: interpolate(replyEnter, [0, 0.4, 1], [0, 1, 1]),
                  transform: `translateY(${interpolate(replyEnter, [0, 1], [12, 0])}px)`,
                }}
              >
                {/* Brine avatar with busy glow */}
                <div
                  style={{
                    position: "relative",
                    width: 34,
                    height: 34,
                    borderRadius: "50%",
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "center",
                    flexShrink: 0,
                    marginTop: 2,
                    boxShadow: busy
                      ? `0 0 0 ${(pulse * 6).toFixed(1)}px rgb(74 212 160 / ${(0.5 * (1 - pulse)).toFixed(2)})`
                      : "none",
                  }}
                >
                  <AnimatedCube color={CLI_COLORS.brine} size={26} />
                </div>

                <div style={{ flex: 1, display: "flex", flexDirection: "column", gap: 12 }}>
                  {/* Tool cards */}
                  {TOOLS.map((t) => {
                    if (frame < t.start) return null;
                    const p = spring({
                      frame: frame - t.start,
                      fps,
                      config: { damping: 18, stiffness: 170 },
                    });
                    const isDone = frame >= t.done;
                    return (
                      <div
                        key={t.subject}
                        style={{
                          display: "flex",
                          alignItems: "center",
                          gap: 12,
                          height: 46,
                          padding: "0 14px",
                          borderRadius: 12,
                          background: "rgb(255 255 255 / 0.03)",
                          border: "1px solid var(--line)",
                          opacity: interpolate(p, [0, 0.4, 1], [0, 1, 1]),
                          transform: `translateY(${interpolate(p, [0, 1], [8, 0])}px)`,
                        }}
                      >
                        <span
                          style={{
                            width: 24,
                            height: 24,
                            borderRadius: 7,
                            display: "inline-flex",
                            alignItems: "center",
                            justifyContent: "center",
                            background: isDone ? "rgb(74 212 160 / 0.14)" : "rgb(255 255 255 / 0.06)",
                            color: isDone ? "var(--green)" : "var(--t2)",
                          }}
                        >
                          {isDone ? (
                            <SvgIcon name="check" size={14} color="var(--green)" />
                          ) : (
                            <span
                              style={{
                                width: 12,
                                height: 12,
                                borderRadius: "50%",
                                border: "2px solid var(--t2)",
                                borderRightColor: "transparent",
                                transform: `rotate(${(frame * 14) % 360}deg)`,
                              }}
                            />
                          )}
                        </span>
                        <span style={{ fontSize: 15, color: "var(--t2)" }}>
                          {isDone ? t.label : "Starting a session…"}
                        </span>
                        <span className="v-mono" style={{ fontSize: 13.5, color: "var(--t4)" }}>
                          {t.subject}
                        </span>
                      </div>
                    );
                  })}

                  {/* Streamed text */}
                  {frame >= 156 && (
                    <p
                      style={{
                        marginTop: 6,
                        fontSize: 18.5,
                        lineHeight: 1.6,
                        color: "var(--t2)",
                      }}
                    >
                      {replyText}
                      {streaming && (
                        <span
                          style={{
                            display: "inline-block",
                            width: 8,
                            height: 20,
                            marginLeft: 4,
                            verticalAlign: "-3px",
                            borderRadius: 2,
                            background: "var(--green)",
                            opacity: Math.floor(frame / 8) % 2 === 0 ? 1 : 0.25,
                          }}
                        />
                      )}
                    </p>
                  )}
                </div>
              </div>
            )}
          </div>

          {/* Composer */}
          <div
            style={{
              borderRadius: 24,
              background: "linear-gradient(180deg, color-mix(in srgb, var(--surface) 92%, white), var(--surface))",
              border: `1px solid ${busy ? "rgb(74 212 160 / 0.35)" : "rgb(255 255 255 / 0.12)"}`,
              boxShadow: "inset 0 1px 0 rgb(255 255 255 / 0.08), 0 24px 50px -24px rgb(0 0 0 / 0.9)",
              padding: "16px 18px 14px",
            }}
          >
            <div
              style={{
                minHeight: 36,
                fontSize: 17,
                lineHeight: 1.5,
                color: composerText ? "var(--t1)" : "var(--t4)",
              }}
            >
              {composerText || (busy ? "Brine is working…" : "Ask Brine")}
              {!sent && frame >= 6 && (
                <span
                  style={{
                    display: "inline-block",
                    width: 2,
                    height: 19,
                    background: "var(--green)",
                    marginLeft: 2,
                    verticalAlign: "-3px",
                  }}
                />
              )}
            </div>
            <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", marginTop: 12 }}>
              <span
                style={{
                  display: "inline-flex",
                  alignItems: "center",
                  gap: 8,
                  height: 30,
                  padding: "0 12px",
                  borderRadius: 999,
                  fontSize: 13,
                  color: "var(--t3)",
                  background: "rgb(255 255 255 / 0.04)",
                }}
              >
                <span style={{ width: 8, height: 8, borderRadius: 2, background: CLI_COLORS.claude }} />
                via Claude Code
              </span>
              <span
                style={{
                  width: 38,
                  height: 38,
                  borderRadius: "50%",
                  background: sent ? "rgb(255 255 255 / 0.1)" : "var(--primary)",
                  color: sent ? "var(--t1)" : "var(--on-primary)",
                  display: "inline-flex",
                  alignItems: "center",
                  justifyContent: "center",
                  transform: frame >= 54 && frame <= 59 ? "scale(0.9)" : "scale(1)",
                }}
              >
                <SvgIcon name="arrow-up" size={18} color={sent ? "var(--t3)" : "var(--on-primary)"} />
              </span>
            </div>
          </div>
        </div>
      </AppFrame>
    </div>
  );
};
