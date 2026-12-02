import type { JoinRequestInfo, MemberInfo } from "../../lib/types";

/** The members of a workspace and the devices asking to join it. */
export type Membership = { members: MemberInfo[]; requests: JoinRequestInfo[] };

export const noMembership: Membership = { members: [], requests: [] };

/**
 * How many devices wait for this device to approve them: every request when
 * this device manages members, else none.
 */
export function pendingJoinCount({ members, requests }: Membership): number {
  return members.some((member) => member.self && member.manages_members) ? requests.length : 0;
}
