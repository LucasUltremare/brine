import type { Device, DeviceRole } from "./api";

/**
 * Why a device can't switch to `next`, or null when it can. A device can't
 * make itself view-only when no other device keeps full access (the server
 * enforces this too).
 */
export function roleBlocked(
  devices: Device[],
  target: Device,
  current: string | undefined,
  next: DeviceRole,
): string | null {
  if (next !== "view" || target.id !== current) return null;
  const othersFull = devices.some((d) => d.id !== target.id && (d.role ?? "full") === "full");
  return othersFull ? null : "Last device with full access";
}
