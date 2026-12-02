import { describe, expect, it } from "vite-plus/test";
import type { MemberInfo } from "../../lib/types";
import { pendingJoinCount } from "./membership";

const member = (overrides: Partial<MemberInfo>) => overrides as MemberInfo;
const requests = [{}, {}] as never[];

describe("pendingJoinCount", () => {
  it("counts the requests for a device that manages members", () => {
    const members = [member({ self: true, manages_members: true })];
    expect(pendingJoinCount({ members, requests })).toBe(2);
  });

  it("counts none when another device manages members", () => {
    const members = [member({ self: true }), member({ manages_members: true })];
    expect(pendingJoinCount({ members, requests })).toBe(0);
  });
});
