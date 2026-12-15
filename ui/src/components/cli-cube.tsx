import { Cube, cn } from "../brand";
import type { CLI, SessionStatus } from "../lib/sessions";

export const CLI_COLOR: Record<CLI, string> = {
  claude: "#ff944a",
  codex: "#82c5e6",
  gemini: "#a78bfa",
  antigravity: "#f58fb8",
  local: "#8fd6b4",
  shell: "#94aacd",
};

/** Brine's own cube: neutral salt, so green stays a state colour. */
export const BRINE_CUBE = "#ececee";
const DIM = "#55555a";

/** A session's cube: CLI colour; it forms while starting, crystallizes when new, dims when not running. */
export function CliCube({
  cli,
  status,
  fresh,
  size = 34,
}: {
  cli: CLI;
  status: SessionStatus;
  fresh?: boolean;
  size?: number;
}) {
  const color = status === "running" || status === "creating" ? CLI_COLOR[cli] : DIM;
  return (
    <span className={cn("relative inline-flex shrink-0", status === "error" && "opacity-60")}>
      <Cube
        color={color}
        size={size}
        className={status === "creating" ? "forming" : fresh ? "crystallize" : undefined}
      />
    </span>
  );
}

export function BrineCube({ size = 26, className }: { size?: number; className?: string }) {
  return <Cube color={BRINE_CUBE} size={size} className={cn("brine-logo", className)} title="Brine" />;
}
