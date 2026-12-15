import React from "react";
import { interpolate } from "remotion";
import { AnimatedCube, CLI_COLORS } from "./Cube";

export type SessionPhase = "working" | "done" | "waiting" | "starting";

export const CLI_LABELS = {
  claude: "Claude Code",
  codex: "Codex",
  gemini: "Gemini CLI",
  antigravity: "Antigravity",
  shell: "Shell",
} as const;

export type AgentCli = keyof typeof CLI_LABELS;

export const SvgIcon: React.FC<{
  name: "branch" | "term" | "check" | "plus" | "chat" | "spark" | "layers" | "folder" | "upload" | "arrow-up" | "box";
  size?: number;
  color?: string;
}> = ({ name, size = 16, color = "currentColor" }) => {
  const common = {
    width: size,
    height: size,
    viewBox: "0 0 24 24",
    fill: "none",
    stroke: color,
    strokeWidth: 2,
    strokeLinecap: "round" as const,
    strokeLinejoin: "round" as const,
    style: { flexShrink: 0, display: "block" },
  };
  switch (name) {
    case "branch":
      return (
        <svg {...common}>
          <circle cx="6" cy="6" r="3" />
          <circle cx="18" cy="6" r="3" />
          <circle cx="6" cy="18" r="3" />
          <path d="M6 9v6" />
          <path d="M18 9a6 6 0 0 1-6 6H9" />
        </svg>
      );
    case "term":
      return (
        <svg {...common}>
          <polyline points="4 17 10 11 4 5" />
          <line x1="12" y1="19" x2="20" y2="19" />
        </svg>
      );
    case "check":
      return (
        <svg {...common} strokeWidth={2.5}>
          <polyline points="20 6 9 17 4 12" />
        </svg>
      );
    case "plus":
      return (
        <svg {...common} strokeWidth={2.2}>
          <line x1="12" y1="5" x2="12" y2="19" />
          <line x1="5" y1="12" x2="19" y2="12" />
        </svg>
      );
    case "chat":
      return (
        <svg {...common}>
          <path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" />
        </svg>
      );
    case "spark":
      return (
        <svg {...common}>
          <path d="M12 3l1.8 5.2L19 10l-5.2 1.8L12 17l-1.8-5.2L5 10l5.2-1.8L12 3z" />
        </svg>
      );
    case "layers":
      return (
        <svg {...common}>
          <polygon points="12 2 2 7 12 12 22 7 12 2" />
          <polyline points="2 17 12 22 22 17" />
          <polyline points="2 12 12 17 22 12" />
        </svg>
      );
    case "folder":
      return (
        <svg {...common}>
          <path d="M22 19a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h5l2 3h9a2 2 0 0 1 2 2z" />
        </svg>
      );
    case "upload":
      return (
        <svg {...common}>
          <path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4" />
          <polyline points="17 8 12 3 7 8" />
          <line x1="12" y1="3" x2="12" y2="15" />
        </svg>
      );
    case "arrow-up":
      return (
        <svg {...common} strokeWidth={2.4}>
          <line x1="12" y1="19" x2="12" y2="5" />
          <polyline points="5 12 12 5 19 12" />
        </svg>
      );
    case "box":
      return (
        <svg {...common}>
          <path d="M21 16V8a2 2 0 0 0-1-1.73l-7-4a2 2 0 0 0-2 0l-7 4A2 2 0 0 0 3 8v8a2 2 0 0 0 1 1.73l7 4a2 2 0 0 0 2 0l7-4A2 2 0 0 0 21 16z" />
          <polyline points="3.27 6.96 12 12.01 20.73 6.96" />
          <line x1="12" y1="22.08" x2="12" y2="12" />
        </svg>
      );
  }
};

/** Frame-accurate Brine StatusChip mirroring `.chip.working`, `.chip.done`, `.chip.starting`. */
export const StatusChip: React.FC<{ phase: SessionPhase; frame: number }> = ({ phase, frame }) => {
  const pulse = (Math.sin((frame / 30) * Math.PI * 1.4) + 1) / 2;
  const sweep = ((frame * 2.1) % 200) - 60;

  if (phase === "working") {
    return (
      <span
        style={{
          position: "relative",
          display: "inline-flex",
          alignItems: "center",
          gap: 7,
          height: 28,
          padding: "0 12px 0 9px",
          borderRadius: 999,
          fontSize: 13,
          fontWeight: 600,
          color: "var(--green)",
          background: "rgb(74 212 160 / 0.12)",
          border: "1px solid rgb(74 212 160 / 0.28)",
          overflow: "hidden",
          flexShrink: 0,
        }}
      >
        <span
          style={{
            position: "absolute",
            inset: 0,
            width: "55%",
            transform: `translateX(${sweep}%)`,
            background: "linear-gradient(90deg, transparent, rgb(74 212 160 / 0.2), transparent)",
            pointerEvents: "none",
          }}
        />
        <span
          style={{
            width: 7,
            height: 7,
            borderRadius: "50%",
            background: "var(--green)",
            boxShadow: `0 0 0 ${(pulse * 5).toFixed(1)}px rgb(74 212 160 / ${(0.55 * (1 - pulse)).toFixed(2)})`,
          }}
        />
        Working
      </span>
    );
  }

  if (phase === "done") {
    return (
      <span
        style={{
          display: "inline-flex",
          alignItems: "center",
          gap: 6,
          height: 28,
          padding: "0 12px 0 9px",
          borderRadius: 999,
          fontSize: 13,
          fontWeight: 600,
          color: "var(--done)",
          background: "rgb(130 197 230 / 0.12)",
          border: "1px solid rgb(130 197 230 / 0.32)",
          flexShrink: 0,
        }}
      >
        <SvgIcon name="check" size={13} color="var(--done)" />
        Done
      </span>
    );
  }

  return (
    <span
      style={{
        display: "inline-flex",
        alignItems: "center",
        gap: 6,
        height: 28,
        padding: "0 12px 0 9px",
        borderRadius: 999,
        fontSize: 13,
        fontWeight: 600,
        color: "var(--w-100)",
        background: "rgb(255 255 255 / 0.08)",
        border: "1px solid rgb(255 255 255 / 0.14)",
        flexShrink: 0,
      }}
    >
      <span
        style={{
          width: 7,
          height: 7,
          borderRadius: "50%",
          background: "currentColor",
          opacity: 0.4 + pulse * 0.6,
        }}
      />
      Starting
    </span>
  );
};

export interface SessionCardData {
  name: string;
  cli: AgentCli;
  project: string;
  branch: string;
  phase: SessionPhase;
  verb: string;
  detail: string;
  cpu: number;
  memPct: number;
  memLabel: string;
  disk: string;
  diff?: { files: number; add: number; del: number; commits: number };
  prBadge?: string;
}

export const SessionCard: React.FC<{
  data: SessionCardData;
  frame: number;
  assembleStart?: number;
  highlightPR?: boolean;
  style?: React.CSSProperties;
}> = ({ data, frame, assembleStart, highlightPR, style }) => {
  const cliColor = CLI_COLORS[data.cli];
  const sweep = ((frame * 2.4) % 260) - 80;

  return (
    <article
      className="v-card"
      style={{
        position: "relative",
        display: "flex",
        flexDirection: "column",
        gap: 14,
        padding: "20px 20px 14px 22px",
        overflow: "hidden",
        ...style,
      }}
    >
      {/* Left CLI colour bar */}
      <span
        style={{
          position: "absolute",
          left: 0,
          top: 18,
          bottom: 18,
          width: 3,
          borderRadius: 3,
          background: cliColor,
        }}
      />

      {/* Header */}
      <div style={{ display: "flex", alignItems: "flex-start", gap: 14 }}>
        <AnimatedCube color={cliColor} size={42} frame={frame} assembleStart={assembleStart} />
        <div style={{ minWidth: 0, flex: 1 }}>
          <div style={{ fontSize: 18, fontWeight: 600, color: "var(--t1)", letterSpacing: "-0.015em" }}>
            {data.name}
          </div>
          <div style={{ fontSize: 14, color: "var(--t3)", marginTop: 2 }}>
            {CLI_LABELS[data.cli]} · {data.project}
          </div>
          <div
            className="v-mono"
            style={{
              display: "flex",
              alignItems: "center",
              gap: 6,
              fontSize: 13,
              color: "var(--t3)",
              marginTop: 5,
            }}
          >
            <SvgIcon name="branch" size={13} color="var(--t4)" />
            <span>{data.branch}</span>
          </div>
        </div>
        <StatusChip phase={data.phase} frame={frame} />
      </div>

      {/* Activity / Diff strip */}
      <div
        className="v-mono"
        style={{
          position: "relative",
          display: "flex",
          alignItems: "center",
          justifyContent: "space-between",
          gap: 10,
          height: 38,
          padding: "0 12px",
          borderRadius: 10,
          background: "var(--sink)",
          fontSize: 13,
          color: "var(--t3)",
          overflow: "hidden",
        }}
      >
        {data.phase === "done" && data.diff ? (
          <>
            <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
              {data.diff.files} files · <span style={{ color: "var(--green)" }}>+{data.diff.add}</span>{" "}
              <span style={{ color: "var(--danger)" }}>−{data.diff.del}</span> · {data.diff.commits} commits
            </span>
            {data.prBadge ? (
              <span
                style={{
                  display: "inline-flex",
                  alignItems: "center",
                  gap: 5,
                  height: 24,
                  padding: "0 10px",
                  borderRadius: 999,
                  fontSize: 12,
                  fontWeight: 600,
                  color: "#06140e",
                  background: "var(--green)",
                  flexShrink: 0,
                }}
              >
                <SvgIcon name="check" size={12} color="#06140e" />
                {data.prBadge}
              </span>
            ) : (
              <span
                style={{
                  display: "inline-flex",
                  alignItems: "center",
                  gap: 6,
                  height: 26,
                  padding: "0 11px",
                  borderRadius: 999,
                  fontSize: 12,
                  fontWeight: 600,
                  fontFamily: "var(--font-sans)",
                  color: highlightPR ? "var(--on-primary)" : "var(--t1)",
                  background: highlightPR ? "var(--primary)" : "var(--raised)",
                  border: `1px solid ${highlightPR ? "var(--primary)" : "var(--line-2)"}`,
                  flexShrink: 0,
                }}
              >
                <SvgIcon name="upload" size={12} color={highlightPR ? "var(--on-primary)" : "var(--t1)"} />
                Open PR
              </span>
            )}
          </>
        ) : (
          <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
            <b style={{ fontWeight: 500, color: "var(--w-200)" }}>{data.verb}</b> {data.detail}
          </span>
        )}
        {data.phase === "working" && (
          <span
            style={{
              position: "absolute",
              left: 0,
              right: 0,
              bottom: 0,
              height: 2,
              width: "42%",
              transform: `translateX(${sweep}%)`,
              background: "linear-gradient(90deg, transparent, rgb(74 212 160 / 0.65), transparent)",
            }}
          />
        )}
      </div>

      {/* Resource meters */}
      <div className="v-mono" style={{ display: "flex", alignItems: "center", gap: 18, fontSize: 12.5 }}>
        <Meter label="CPU" pct={data.cpu} text={`${Math.round(data.cpu)}%`} />
        <Meter label="MEM" pct={data.memPct} text={data.memLabel} />
        <span style={{ marginLeft: "auto", color: "var(--t4)", fontSize: 12 }}>
          DISK <span style={{ color: "var(--w-300)", marginLeft: 4 }}>{data.disk}</span>
        </span>
      </div>

      {/* Footer */}
      <div
        style={{
          display: "flex",
          alignItems: "center",
          paddingTop: 10,
          borderTop: "1px solid var(--line)",
          color: "var(--t2)",
          fontSize: 13.5,
          fontWeight: 500,
          gap: 7,
        }}
      >
        <SvgIcon name="term" size={15} color="var(--t3)" />
        <span>Open terminal</span>
      </div>
    </article>
  );
};

const Meter: React.FC<{ label: string; pct: number; text: string }> = ({ label, pct, text }) => (
  <span style={{ display: "inline-flex", alignItems: "center", gap: 7 }}>
    <span style={{ fontSize: 11, color: "var(--t4)", letterSpacing: "0.04em" }}>{label}</span>
    <span
      style={{
        position: "relative",
        width: 46,
        height: 5,
        borderRadius: 3,
        background: "rgb(255 255 255 / 0.1)",
        overflow: "hidden",
      }}
    >
      <span
        style={{
          position: "absolute",
          inset: "0 auto 0 0",
          width: `${Math.max(2, Math.min(100, pct))}%`,
          borderRadius: 3,
          background: pct > 80 ? "var(--w-50)" : "var(--w-400)",
        }}
      />
    </span>
    <span style={{ color: "var(--w-300)" }}>{text}</span>
  </span>
);

/** Authentic Brine desktop window frame with sidebar + main content area. */
export const AppFrame: React.FC<{
  activeNav: "live" | "chat" | "all";
  title: string;
  subtitle?: string;
  liveSessions?: Array<{ name: string; cli: AgentCli; phase: SessionPhase }>;
  frame: number;
  headerRight?: React.ReactNode;
  children: React.ReactNode;
}> = ({ activeNav, title, subtitle, liveSessions = [], frame, headerRight, children }) => {
  const pulse = (Math.sin((frame / 30) * Math.PI * 1.4) + 1) / 2;

  return (
    <div
      style={{
        width: 1680,
        height: 880,
        borderRadius: 26,
        background: "var(--bg)",
        border: "1px solid rgb(255 255 255 / 0.11)",
        boxShadow: "0 45px 110px -25px rgb(0 0 0 / 0.85), inset 0 1px 0 rgb(255 255 255 / 0.08)",
        display: "flex",
        padding: 14,
        gap: 14,
        overflow: "hidden",
      }}
    >
      {/* Sidebar */}
      <aside
        style={{
          width: 300,
          flexShrink: 0,
          borderRadius: 20,
          background: "var(--panel)",
          border: "1px solid var(--line)",
          boxShadow: "var(--edge)",
          padding: 14,
          display: "flex",
          flexDirection: "column",
          gap: 4,
        }}
      >
        {/* Brand */}
        <div style={{ display: "flex", alignItems: "center", gap: 10, height: 42, padding: "0 6px", marginBottom: 8 }}>
          <AnimatedCube color={CLI_COLORS.brine} size={28} />
          <span style={{ fontSize: 17, fontWeight: 600, letterSpacing: "-0.02em", color: "var(--t1)" }}>
            saltbe <span style={{ fontWeight: 400, color: "var(--t3)" }}>brine</span>
          </span>
          <span
            className="v-mono"
            style={{
              marginLeft: "auto",
              display: "inline-flex",
              alignItems: "center",
              gap: 6,
              fontSize: 12,
              color: "var(--t3)",
            }}
          >
            <span
              style={{
                width: 7,
                height: 7,
                borderRadius: "50%",
                background: "var(--green)",
                boxShadow: `0 0 0 ${(pulse * 4).toFixed(1)}px rgb(74 212 160 / ${(0.5 * (1 - pulse)).toFixed(2)})`,
              }}
            />
            live
          </span>
        </div>

        <SideNavItem
          icon="spark"
          label="Live sessions"
          active={activeNav === "live"}
          right={
            <span className="v-mono" style={{ color: "var(--green)", fontSize: 12.5 }}>
              {liveSessions.length} live
            </span>
          }
        />
        <SideNavItem icon="chat" label="Ask Brine" active={activeNav === "chat"} />
        <SideNavItem
          icon="layers"
          label="All sessions"
          active={activeNav === "all"}
          right={
            <span
              className="v-mono"
              style={{
                fontSize: 11.5,
                padding: "2px 7px",
                borderRadius: 6,
                background: "rgb(255 255 255 / 0.07)",
                color: "var(--t3)",
              }}
            >
              {Math.max(liveSessions.length, 4)}
            </span>
          }
        />

        <div
          style={{
            marginTop: 14,
            padding: "0 10px",
            fontSize: 11.5,
            fontWeight: 600,
            letterSpacing: "0.07em",
            textTransform: "uppercase",
            color: "var(--t4)",
          }}
        >
          Workspace
        </div>
        <SideNavItem icon="folder" label="acme-api" active={false} />

        {liveSessions.length > 0 && (
          <div
            style={{
              marginLeft: 18,
              paddingLeft: 10,
              borderLeft: "1px solid var(--line)",
              display: "flex",
              flexDirection: "column",
              gap: 3,
              marginTop: 2,
            }}
          >
            {liveSessions.map((s) => (
              <div
                key={s.name}
                style={{
                  display: "flex",
                  alignItems: "center",
                  gap: 8,
                  height: 32,
                  padding: "0 8px",
                  borderRadius: 8,
                  fontSize: 13.5,
                  color: "var(--t2)",
                }}
              >
                <AnimatedCube color={CLI_COLORS[s.cli]} size={15} />
                <span style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", flex: 1 }}>
                  {s.name}
                </span>
                <span
                  style={{
                    fontSize: 11.5,
                    fontWeight: 500,
                    color: s.phase === "done" ? "var(--done)" : "var(--green)",
                  }}
                >
                  {s.phase === "done" ? "Done" : "Working"}
                </span>
              </div>
            ))}
          </div>
        )}
      </aside>

      {/* Main Column */}
      <div style={{ flex: 1, minWidth: 0, display: "flex", flexDirection: "column" }}>
        <header
          style={{
            height: 58,
            display: "flex",
            alignItems: "center",
            justifyContent: "space-between",
            padding: "0 10px",
            flexShrink: 0,
          }}
        >
          <div>
            <div style={{ fontSize: 22, fontWeight: 500, color: "var(--t1)", letterSpacing: "-0.02em" }}>{title}</div>
            {subtitle && <div style={{ fontSize: 13, color: "var(--t3)" }}>{subtitle}</div>}
          </div>
          {headerRight}
        </header>
        <div style={{ flex: 1, minHeight: 0, position: "relative", padding: "8px 10px 10px" }}>{children}</div>
      </div>
    </div>
  );
};

const SideNavItem: React.FC<{
  icon: "spark" | "chat" | "layers" | "folder";
  label: string;
  active: boolean;
  right?: React.ReactNode;
}> = ({ icon, label, active, right }) => (
  <div
    style={{
      display: "flex",
      alignItems: "center",
      gap: 10,
      height: 36,
      padding: "0 10px",
      borderRadius: 10,
      background: active ? "rgb(255 255 255 / 0.085)" : "transparent",
      boxShadow: active ? "var(--edge)" : "none",
      color: active ? "var(--t1)" : "var(--t2)",
      fontSize: 14,
      fontWeight: active ? 500 : 400,
    }}
  >
    <SvgIcon name={icon} size={16} color={active ? "var(--t1)" : "var(--t4)"} />
    <span style={{ flex: 1 }}>{label}</span>
    {right}
  </div>
);

/** Crisp chapter header bar at the top of product scenes. */
export const SceneHeader: React.FC<{
  step: string;
  headline: string;
  frame: number;
}> = ({ step, headline, frame }) => {
  const opacity = interpolate(frame, [0, 14], [0, 1], { extrapolateLeft: "clamp", extrapolateRight: "clamp" });
  const y = interpolate(frame, [0, 14], [8, 0], { extrapolateLeft: "clamp", extrapolateRight: "clamp" });
  return (
    <div
      style={{
        display: "flex",
        alignItems: "center",
        gap: 16,
        marginBottom: 24,
        opacity,
        transform: `translateY(${y}px)`,
      }}
    >
      <span
        className="v-mono"
        style={{
          padding: "5px 12px",
          borderRadius: 999,
          fontSize: 13,
          fontWeight: 600,
          letterSpacing: "0.06em",
          color: "var(--green)",
          background: "rgb(74 212 160 / 0.1)",
          border: "1px solid rgb(74 212 160 / 0.25)",
        }}
      >
        {step}
      </span>
      <span
        style={{
          fontSize: 28,
          fontWeight: 500,
          letterSpacing: "-0.02em",
          color: "var(--t1)",
        }}
      >
        {headline}
      </span>
    </div>
  );
};
