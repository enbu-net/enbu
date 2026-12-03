import { Alert } from "../../components/ui";
import type { MemberInfo } from "../../lib/types";
import { m } from "../../paraglide/messages";

/** The fewest admins that keep a workspace repairable. */
export const RECOMMENDED_ADMINS = 3;

/**
 * Recommends more admins while there are fewer than RECOMMENDED_ADMINS: when
 * the only two remove each other at once, or the only one loses its device,
 * nobody can change the members again and the workspace is created anew.
 */
export function FewAdminsHint({ members }: { members: MemberInfo[] }) {
  const admins = members.filter((member) => member.manages_members).length;
  if (admins === 0 || admins >= RECOMMENDED_ADMINS) return null;
  // A lone device is the stronger warning: losing it loses every value.
  const text = members.length === 1 ? m.init_secondDevice() : m.members_fewAdmins();
  return (
    <Alert.Root role="note" borderRadius="md" borderWidth="1px" py={3} px={4} mb="4">
      <Alert.Indicator aria-hidden="true" />
      <Alert.Content fontSize="sm">{text}</Alert.Content>
    </Alert.Root>
  );
}
