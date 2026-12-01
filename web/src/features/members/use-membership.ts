import { backend } from "../../lib/backend";
import { useQuery } from "../../lib/use-query";
import type { Membership } from "./membership";

/** Reads the members and the join requests together. */
export async function loadMembership(): Promise<Membership> {
  const [members, requests] = await Promise.all([
    backend.ListMembers(),
    backend.ListJoinRequests(),
  ]);
  return { members, requests };
}

/** The members and pending join requests of the selected repository (none for no repository). */
export function useMembership(repoPath: string) {
  return useQuery(repoPath || null, loadMembership);
}
