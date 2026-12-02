import { useEffect } from "react";
import { UserPlus } from "lucide-react";
import { Alert, Button } from "../../components/ui";
import { useQuery } from "../../lib/use-query";
import { noMembership, pendingJoinCount } from "../members/membership";
import { loadMembership } from "../members/use-membership";
import { m } from "../../paraglide/messages";

/** How often an admin's dashboard looks for new join requests, in milliseconds. */
export const joinRequestPollInterval = 30000;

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

export function JoinRequestsBanner({ count, onReview }: { count: number; onReview: () => void }) {
  if (count === 0) return null;
  return (
    <Alert.Root role="status" borderRadius="md" borderWidth="1px" py={3} px={4} mb="4">
      <UserPlus size={16} aria-hidden="true" />
      <Alert.Content display="flex" flexWrap="wrap" alignItems="center" gap="3" fontSize="sm">
        {m.dashboard_joinRequests({ count })}
      </Alert.Content>
      <Button size="sm" onClick={onReview}>
        {m.dashboard_reviewJoinRequests()}
      </Button>
    </Alert.Root>
  );
}
