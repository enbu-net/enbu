import { useEffect, useId, useState, type RefObject } from "react";
import { HStack, VStack, styled } from "styled-system/jsx";
import { Button, Heading, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { ModalDialog } from "../../components/modal-dialog";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type { MemberInfo, RoleInfo } from "../../lib/types";
import { m } from "../../paraglide/messages";
import { getLocale } from "../../paraglide/runtime";

/** A role's name in the person's language, as the policy declares it. */
export function roleTitle(role: RoleInfo | undefined, name: string): string {
  return role?.title?.[getLocale()] || role?.title?.en || name;
}

/**
 * The workspace roles of one member, as the workspace policy declares them.
 * Giving a role can let a device approve others, so it waits until the admin
 * says they compared the fingerprint; taking one away does not.
 */
export function RolesDialog({
  member,
  triggerRef,
  onChanged,
  onClose,
}: {
  member: MemberInfo;
  triggerRef?: RefObject<HTMLElement | null>;
  onChanged: () => Promise<void>;
  onClose: () => void;
}) {
  const titleId = useId();
  const descriptionId = useId();
  const [roles, setRoles] = useState<RoleInfo[]>([]);
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<DisplayError | null>(null);

  useEffect(() => {
    let live = true;
    backend.ListRoles().then(
      (list) => {
        if (live) setRoles(list.filter((role) => role.scope === "workspace"));
      },
      (err: unknown) => {
        if (live) setError(toDisplayError(err));
      },
    );
    return () => {
      live = false;
    };
  }, []);

  const held = new Set(member.roles.filter((r) => !r.env).map((r) => r.role));
  async function toggle(role: string, on: boolean) {
    setBusy(true);
    setError(null);
    try {
      await backend.SetRole(member.device_id, role, "", on);
      await onChanged();
    } catch (err) {
      setError(toDisplayError(err));
    } finally {
      setBusy(false);
    }
  }

  const name = member.name || member.fingerprint;
  return (
    <ModalDialog
      labelledBy={titleId}
      describedBy={descriptionId}
      dismissible={!busy}
      returnFocusRef={triggerRef}
      onClose={onClose}
    >
      <Heading id={titleId} size="lg" fontWeight="extrabold">
        {m.roles_title({ name })}
      </Heading>
      <Text id={descriptionId} fontSize="sm" color="fg.muted" mt="2">
        {m.roles_description()}
      </Text>
      <Text fontSize="sm" mt="3" fontFamily="mono" data-testid="roles-fingerprint">
        {member.fingerprint}
      </Text>
      {!member.self && (
        <styled.label display="flex" alignItems="center" gap="2" mt="2">
          <input
            type="checkbox"
            checked={confirmed}
            onChange={(event) => setConfirmed(event.target.checked)}
          />
          <Text fontSize="sm">{m.members_fingerprintConfirmed()}</Text>
        </styled.label>
      )}
      {error && (
        <styled.div mt="3">
          <ErrorAlert error={error} onDismiss={() => setError(null)} />
        </styled.div>
      )}
      <styled.fieldset mt="4" disabled={busy}>
        <styled.legend fontWeight="semibold" fontSize="sm" mb="2">
          {m.roles_legend()}
        </styled.legend>
        <VStack alignItems="stretch" gap="3">
          {roles.map((role) => {
            const on = held.has(role.name);
            const description = role.description?.[getLocale()] || role.description?.en || "";
            return (
              <styled.label key={role.name} display="flex" alignItems="start" gap="2">
                <input
                  type="checkbox"
                  checked={on}
                  disabled={!on && !confirmed && !member.self}
                  onChange={(event) => void toggle(role.name, event.target.checked)}
                />
                <VStack alignItems="start" gap="0">
                  <Text fontSize="sm">{roleTitle(role, role.name)}</Text>
                  {description && (
                    <Text fontSize="xs" color="fg.muted">
                      {description}
                    </Text>
                  )}
                </VStack>
              </styled.label>
            );
          })}
        </VStack>
      </styled.fieldset>
      <HStack justify="end" mt="6">
        <Button variant="outline" disabled={busy} onClick={onClose}>
          {m.access_done()}
        </Button>
      </HStack>
    </ModalDialog>
  );
}
