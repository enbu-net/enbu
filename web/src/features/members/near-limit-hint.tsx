import { Alert } from "../../components/ui";
import { useSession } from "../../lib/session";
import { useControlUsage } from "../../lib/use-control-usage";
import { m } from "../../paraglide/messages";

/** Tells an admin the member history is nearly full, before nobody can open the workspace. */
export function NearLimitHint() {
  const { repo } = useSession();
  const usage = useControlUsage(repo ? `${repo.path}:${repo.storage}` : null);
  if (!usage?.near_limit) return null;
  return (
    <Alert.Root role="note" borderRadius="md" borderWidth="1px" py={3} px={4} mb="4">
      <Alert.Indicator aria-hidden="true" />
      <Alert.Content fontSize="sm">{m.members_nearLimit()}</Alert.Content>
    </Alert.Root>
  );
}
