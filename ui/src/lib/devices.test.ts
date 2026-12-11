import { describe, expect, it } from "vitest";
import type { Device } from "./api";
import { roleBlocked } from "./devices";

const dev = (id: string, role?: Device["role"]): Device =>
  ({ id, name: id, role, created_at: "", last_seen_at: "" }) satisfies Device;

describe("roleBlocked", () => {
  it("refuses to demote this device when it is the last full one", () => {
    const ds = [dev("d-a", "full"), dev("d-b", "view")];
    expect(roleBlocked(ds, ds[0]!, "d-a", "view")).toBe("Last device with full access");
  });
  it("allows it when another device is full (no role means full)", () => {
    const ds = [dev("d-a", "full"), dev("d-b")];
    expect(roleBlocked(ds, ds[0]!, "d-a", "view")).toBeNull();
  });
  it("allows demoting other devices and promoting", () => {
    const ds = [dev("d-a", "full"), dev("d-b", "full")];
    expect(roleBlocked([ds[0]!], ds[0]!, "d-x", "view")).toBeNull();
    expect(roleBlocked([ds[0]!], ds[0]!, "d-a", "full")).toBeNull();
  });
});
