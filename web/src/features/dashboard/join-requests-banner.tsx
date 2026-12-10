import { UserPlus } from "lucide-react";
import { Alert, Button } from "../../components/ui";
import { m } from "../../paraglide/messages";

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
