import React from "react";
import { interpolate, spring, useCurrentFrame, useVideoConfig } from "remotion";
import { AnimatedCube, CLI_COLORS } from "../components/Cube";
import { AppFrame, SceneHeader, SessionCard, SvgIcon } from "../components/BrineUI";

const TYPED_NAME = "fix-auth-tests";

export const CreateSessionScene: React.FC = () => {
  const frame = useCurrentFrame();
  const { fps } = useVideoConfig();

  // Timeline:
  // 0–22: App frame & New Session modal enters
  // 26–66: Typing session name "fix-auth-tests"
  // 74–90: Click "Start session" button (press effect at 78–85)
  // 92–112: Modal closes, new session card crystallizes into the grid!
  const modalOut = frame >= 92;

  const modalIn = spring({
    frame: frame - 8,
    fps,
    config: { damping: 18, stiffness: 150, mass: 0.8 },
  });
  const modalClose = spring({
    frame: frame - 92,
    fps,
    config: { damping: 20, stiffness: 180 },
  });

  const modalOpacity = modalOut
    ? interpolate(modalClose, [0, 1], [1, 0])
    : interpolate(modalIn, [0, 0.4, 1], [0, 1, 1]);
  const modalScale = modalOut ? interpolate(modalClose, [0, 1], [1, 0.96]) : interpolate(modalIn, [0, 1], [0.95, 1]);

  const chars = Math.floor(
    interpolate(frame, [26, 64], [0, TYPED_NAME.length], {
      extrapolateLeft: "clamp",
      extrapolateRight: "clamp",
    }),
  );
  const typed = TYPED_NAME.slice(0, chars);
  const showCaret = frame >= 24 && frame < 76 && Math.floor(frame / 10) % 2 === 0;

  const pressing = frame >= 78 && frame <= 86;
  const btnScale = pressing ? 0.965 : 1;

  const cardSpring = spring({
    frame: frame - 104,
    fps,
    config: { damping: 16, stiffness: 140, mass: 0.8 },
  });
  const cardStarted = frame >= 104;
  const cardWorking = frame >= 145;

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
          step="01 · CREATE A SESSION"
          headline="Launch an isolated coding container in a second."
          frame={frame}
        />
      </div>

      <AppFrame
        activeNav="all"
        title="All sessions"
        subtitle={cardStarted ? "1 session · 1 live" : "0 sessions"}
        liveSessions={
          cardStarted ? [{ name: TYPED_NAME, cli: "claude", phase: cardWorking ? "working" : "starting" }] : []
        }
        frame={frame}
        headerRight={
          <div
            style={{
              display: "inline-flex",
              alignItems: "center",
              gap: 8,
              height: 38,
              padding: "0 18px",
              borderRadius: 999,
              background: "var(--primary)",
              color: "var(--on-primary)",
              fontSize: 14,
              fontWeight: 600,
            }}
          >
            <SvgIcon name="plus" size={16} color="var(--on-primary)" />
            New session
          </div>
        }
      >
        {/* Background grid where the newly created session crystallizes */}
        <div
          style={{
            display: "grid",
            gridTemplateColumns: "repeat(2, 1fr)",
            gap: 18,
            paddingTop: 12,
          }}
        >
          {cardStarted && (
            <div
              style={{
                opacity: interpolate(cardSpring, [0, 0.4, 1], [0, 1, 1]),
                transform: `translateY(${interpolate(cardSpring, [0, 1], [16, 0])}px)`,
              }}
            >
              <SessionCard
                frame={frame}
                assembleStart={106}
                data={{
                  name: TYPED_NAME,
                  cli: "claude",
                  project: "acme-api",
                  branch: "brine/fix-auth-tests",
                  phase: cardWorking ? "working" : "starting",
                  verb: cardWorking ? "Reading" : "Booting",
                  detail: cardWorking ? "internal/auth/token_test.go" : "isolated container & git clone…",
                  cpu: cardWorking ? interpolate(frame, [145, 195], [14, 42], { extrapolateRight: "clamp" }) : 8,
                  memPct: cardWorking ? 28 : 12,
                  memLabel: cardWorking ? "412 MB" : "180 MB",
                  disk: "148 MB",
                }}
              />
            </div>
          )}
        </div>

        {/* New Session Glass Dialog Overlay */}
        {modalOpacity > 0.01 && (
          <div
            style={{
              position: "absolute",
              inset: 0,
              display: "flex",
              alignItems: "center",
              justifyContent: "center",
              background: `rgb(0 0 0 / ${(0.56 * modalOpacity).toFixed(3)})`,
              borderRadius: 16,
            }}
          >
            <div
              className="v-glass"
              style={{
                width: 560,
                padding: "28px 30px 30px",
                opacity: modalOpacity,
                transform: `scale(${modalScale})`,
              }}
            >
              <div style={{ fontSize: 21, fontWeight: 500, color: "var(--t1)", marginBottom: 22 }}>New session</div>

              {/* Project field */}
              <div style={{ marginBottom: 18 }}>
                <div
                  style={{
                    fontSize: 11.5,
                    fontWeight: 600,
                    letterSpacing: "0.07em",
                    textTransform: "uppercase",
                    color: "var(--t4)",
                    marginBottom: 8,
                  }}
                >
                  Project
                </div>
                <div
                  style={{
                    height: 44,
                    padding: "0 14px",
                    borderRadius: 12,
                    background: "rgb(255 255 255 / 0.055)",
                    border: "1px solid var(--line)",
                    display: "flex",
                    alignItems: "center",
                    justifyContent: "space-between",
                    color: "var(--t1)",
                    fontSize: 15,
                  }}
                >
                  <span>acme-api</span>
                  <span className="v-mono" style={{ fontSize: 12.5, color: "var(--t4)" }}>
                    ~/src/acme-api
                  </span>
                </div>
              </div>

              {/* CLI selector */}
              <div style={{ marginBottom: 18 }}>
                <div
                  style={{
                    fontSize: 11.5,
                    fontWeight: 600,
                    letterSpacing: "0.07em",
                    textTransform: "uppercase",
                    color: "var(--t4)",
                    marginBottom: 8,
                  }}
                >
                  Agent CLI
                </div>
                <div style={{ display: "grid", gridTemplateColumns: "repeat(3, 1fr)", gap: 10 }}>
                  {(
                    [
                      { id: "claude", label: "Claude Code", selected: true },
                      { id: "codex", label: "Codex", selected: false },
                      { id: "gemini", label: "Gemini CLI", selected: false },
                    ] as const
                  ).map((item) => (
                    <div
                      key={item.id}
                      style={{
                        display: "flex",
                        alignItems: "center",
                        gap: 10,
                        padding: "11px 12px",
                        borderRadius: 12,
                        background: item.selected ? "rgb(255 255 255 / 0.09)" : "rgb(255 255 255 / 0.03)",
                        border: `1px solid ${item.selected ? "rgb(255 255 255 / 0.34)" : "var(--line)"}`,
                        color: item.selected ? "var(--t1)" : "var(--t3)",
                        fontSize: 14,
                        fontWeight: item.selected ? 500 : 400,
                      }}
                    >
                      <AnimatedCube color={CLI_COLORS[item.id]} size={20} />
                      <span>{item.label}</span>
                    </div>
                  ))}
                </div>
              </div>

              {/* Session name input */}
              <div style={{ marginBottom: 24 }}>
                <div
                  style={{
                    fontSize: 11.5,
                    fontWeight: 600,
                    letterSpacing: "0.07em",
                    textTransform: "uppercase",
                    color: "var(--t4)",
                    marginBottom: 8,
                  }}
                >
                  Session name
                </div>
                <div
                  className="v-mono"
                  style={{
                    height: 44,
                    padding: "0 14px",
                    borderRadius: 12,
                    background: "rgb(255 255 255 / 0.055)",
                    border: `1px solid ${frame >= 24 && frame < 76 ? "rgb(255 255 255 / 0.35)" : "var(--line)"}`,
                    display: "flex",
                    alignItems: "center",
                    color: "var(--t1)",
                    fontSize: 15,
                  }}
                >
                  <span>{typed}</span>
                  {showCaret && (
                    <span
                      style={{
                        display: "inline-block",
                        width: 2,
                        height: 18,
                        background: "var(--green)",
                        marginLeft: 2,
                      }}
                    />
                  )}
                </div>
              </div>

              {/* Submit button */}
              <div
                style={{
                  height: 46,
                  borderRadius: 999,
                  background: "var(--primary)",
                  color: "var(--on-primary)",
                  display: "flex",
                  alignItems: "center",
                  justifyContent: "center",
                  fontSize: 15.5,
                  fontWeight: 600,
                  transform: `scale(${btnScale})`,
                  boxShadow: pressing ? "0 0 0 4px rgb(255 255 255 / 0.16)" : "none",
                }}
              >
                Start session
              </div>
            </div>
          </div>
        )}
      </AppFrame>
    </div>
  );
};
