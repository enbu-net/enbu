import { useEffect } from "react";
import { useQuery } from "../../lib/use-query";
import { noMembership, pendingJoinCount } from "../members/membership";
import { loadMembership } from "../members/use-membership";

/** How often an admin's dashboard looks for new join requests, in milliseconds. */
const joinRequestPollInterval = 30000;

/**
 * The number of devices asking to join, when this device is an admin who can
 * approve them, or 0. It looks again now and then, and whenever the window
 * comes back to the front.
 */
export function usePendingJoinRequests(repoPath: string, paused: boolean) {
  const { data, reload } = useQuery(repoPath && !paused ? repoPath : null, () =>
    // The dashboard shows workspace errors itself; this is only a hint.
    loadMembership().catch(() => noMembership),
  );
  useEffect(() => {
    if (!repoPath || paused) return;
    const check = () => void reload();
    const timer = setInterval(check, joinRequestPollInterval);
    window.addEventListener("focus", check);
    return () => {
      clearInterval(timer);
      window.removeEventListener("focus", check);
    };
  }, [repoPath, paused, reload]);
  return { count: data ? pendingJoinCount(data) : 0, check: reload };
}
