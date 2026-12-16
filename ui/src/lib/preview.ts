// The Preview tab: a session's web server (a dev server such as Vite) in a
// frame next to its terminal. The daemon serves it from an origin of its own
// (internal/preview); everything here only reads states and builds links.

/** A port a web server listens on in the session's container. */
export interface PreviewPort {
  port: number;
  process?: string;
}

/** States of the daemon (internal/preview, plus "cloudflare" from the API). */
export type PreviewState =
  | "ok"
  | "no-server"
  | "port-closed"
  | "starting"
  | "session-off"
  | "creating"
  | "restarting"
  | "lost"
  | "old-image"
  | "busy"
  | "expired"
  | "frame-refused"
  | "no-preview-port"
  | "view-only"
  | "unavailable"
  | "cloudflare";

export interface PreviewInfo {
  state: PreviewState;
  ports: PreviewPort[];
  message?: string;
}

/** What the user sees for each state, and whether it clears up by itself. */
export function previewMessage(state: PreviewState, port?: number): { text: string; retry: boolean } {
  const p = port ?? 0;
  switch (state) {
    case "ok":
      return { text: "", retry: false };
    case "no-server":
      return {
        text: "No web server is running in this session yet. Start one in the terminal (for example npm run dev); the preview opens by itself when it is up.",
        retry: true,
      };
    case "port-closed":
      return { text: `Nothing is listening on port ${p} any more. Choose another port, or start the server again.`, retry: true }; // prettier-ignore
    case "starting":
      return { text: `The server on port ${p} is starting. The preview opens by itself when it answers.`, retry: true };
    case "session-off":
      return { text: "This session is paused or stopped. Resume it to see the preview.", retry: true };
    case "creating":
      return { text: "This session is starting. The preview opens by itself when it is ready.", retry: true };
    case "restarting":
      return { text: "The session's container is not running right now. Trying again…", retry: true };
    case "lost":
      return { text: "Lost the connection to the session. Trying again…", retry: true };
    case "busy":
      return { text: "Too many connections to this session at once. Trying again…", retry: true };
    case "expired":
      return { text: "The preview link expired. Opening it again…", retry: true };
    case "no-preview-port":
      return {
        text: "Every preview port is in use by other sessions. Close a preview or stop a session; this one opens when a port is free.",
        retry: true,
      };
    case "old-image":
      return {
        text: "This session was created from an older image, which has no preview. Create a new session to use it.",
        retry: false,
      };
    case "frame-refused":
      return { text: "This site does not allow being shown inside another page. Open it in a new tab.", retry: false };
    case "view-only":
      return {
        text: "This device can only watch, and previews are off for watching devices: clicking in a site can change its data. The owner can allow it in Settings.",
        retry: false,
      };
    case "cloudflare":
      return {
        text: "The preview is not available through Cloudflare Tunnel: the tunnel publishes one address for Brine, and a site served there would share Brine's own origin. Open Brine over your local network or Tailscale.",
        retry: false,
      };
    case "unavailable":
      return {
        text: "The preview is not available at this address. Open Brine on this computer, on your local network or over Tailscale.",
        retry: false,
      };
  }
  return { text: "Lost the connection to the session. Trying again…", retry: true };
}

/** Ports dev servers usually use, best first, for choosing among several. */
const LIKELY = [5173, 3000, 4321, 8080, 8000, 4200, 5000, 3001, 5174];

/**
 * The port to show: the one chosen before if it still listens, else the
 * likeliest dev server, else the lowest.
 */
export function choosePort(ports: PreviewPort[], remembered?: number): number | undefined {
  if (!ports.length) return undefined;
  if (remembered && ports.some((p) => p.port === remembered)) return remembered;
  for (const l of LIKELY) if (ports.some((p) => p.port === l)) return l;
  return [...ports].sort((a, b) => a.port - b.port)[0]!.port;
}

/** A message posted by the daemon's own pages inside the frame. */
export interface FrameMessage {
  state: PreviewState;
  port?: number;
  ports?: PreviewPort[];
}

/**
 * Reads a postMessage, but only from the frame's own origin: the site in the
 * frame runs there too, so a message is a hint to refresh, never a command.
 */
export function readFrameMessage(e: { origin: string; data: unknown }, frameURL: string | null): FrameMessage | null {
  if (!frameURL) return null;
  let origin: string;
  try {
    origin = new URL(frameURL).origin;
  } catch {
    return null;
  }
  if (e.origin !== origin || typeof e.data !== "object" || e.data === null) return null;
  const m = (e.data as { brinePreview?: unknown }).brinePreview;
  if (typeof m !== "object" || m === null) return null;
  const state = (m as { state?: unknown }).state;
  if (typeof state !== "string" || !/^[a-z-]{2,20}$/.test(state)) return null;
  const port = (m as { port?: unknown }).port;
  return { state: state as PreviewState, port: typeof port === "number" ? port : undefined };
}

/** The sandbox of the frame: the site runs, but cannot reach the page around it. */
export const FRAME_SANDBOX = [
  "allow-scripts",
  "allow-same-origin",
  "allow-forms",
  "allow-modals",
  "allow-popups",
  "allow-downloads",
].join(" ");

/** Phone and desktop widths. */
export type PreviewWidth = "desktop" | "phone";
export const PHONE_WIDTH = 390;

const PORT_KEY = "brine.preview.port.";
const WIDTH_KEY = "brine.preview.width";

export function rememberedPort(session: string): number | undefined {
  const n = Number(localStorage.getItem(PORT_KEY + session));
  return Number.isInteger(n) && n > 0 ? n : undefined;
}

export function rememberPort(session: string, port: number): void {
  localStorage.setItem(PORT_KEY + session, String(port));
}

export function rememberedWidth(): PreviewWidth {
  return localStorage.getItem(WIDTH_KEY) === "phone" ? "phone" : "desktop";
}

export function rememberWidth(w: PreviewWidth): void {
  localStorage.setItem(WIDTH_KEY, w);
}

/** A state from an API error body ({error, state}), if it has one. */
export function stateOf(body: unknown): PreviewState | undefined {
  const s = (body as { state?: unknown } | undefined)?.state;
  return typeof s === "string" ? (s as PreviewState) : undefined;
}
