import { useCallback, useEffect, useRef, useState } from "react";
import { UserPlus } from "lucide-react";
import { Alert, Button } from "../../components/ui";
import { backend } from "../../lib/backend";
import { m } from "../../paraglide/messages";

/** How often an admin's dashboard looks for new join requests, in milliseconds. */
export const joinRequestPollInterval = 30000;

/**
 * The number of devices asking to join, when this device is an admin who can
 * approve them, or 0. It looks again now and then, and whenever the window
 * comes back to the front.
 */
export function usePendingJoinRequests(repoPath: string, paused: boolean) {
  const [count, setCount] = useState(0);
  // Only the newest check may set the count, and none after the dashboard
  // leaves the repository or pauses.
  const latest = useRef(0);
  const check = useCallback(async () => {
    const id = ++latest.current;
    let next = 0;
    try {
      const [members, requests] = await Promise.all([
        backend.ListMembers(),
        backend.ListJoinRequests(),
      ]);
      next = members.some((member) => member.self && member.manages_members) ? requests.length : 0;
    } catch {
      // The dashboard shows workspace errors itself; this is only a hint.
    }
    if (id === latest.current) setCount(next);
  }, []);
  useEffect(() => {
    if (!repoPath || paused) return;
    void check();
    const timer = setInterval(() => void check(), joinRequestPollInterval);
    const onFocus = () => void check();
    window.addEventListener("focus", onFocus);
    return () => {
      clearInterval(timer);
      window.removeEventListener("focus", onFocus);
      latest.current++;
    };
  }, [repoPath, paused, check]);
  return { count, check };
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
