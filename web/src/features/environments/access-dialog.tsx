import { useId, type RefObject } from "react";
import { HStack, VStack, styled } from "styled-system/jsx";
import { Button, Heading, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { ModalDialog } from "../../components/modal-dialog";
import type { EnvInfo } from "../../lib/types";
import { isOneOf } from "../../lib/guards";
import { levelOf, levels } from "./access-level";
import { useEnvironmentAccess } from "./use-environments";
import { m } from "../../paraglide/messages";

/**
 * Who can see one environment: every member, or only the members chosen
 * here (`enbu switch --restrict` and `enbu member role viewer|editor --env`).
 * The workspace policy decides who may change it; a refusal shows as an error.
 */
export function AccessDialog({
  environment,
  triggerRef,
  onChanged,
  onClose,
}: {
  environment: EnvInfo;
  triggerRef?: RefObject<HTMLElement | null>;
  onChanged: () => Promise<void>;
  onClose: () => void;
}) {
  const titleId = useId();
  const descriptionId = useId();
  const { members, resource, busy, error, dismiss, restrict, setLevel } = useEnvironmentAccess(
    environment,
    onChanged,
  );

  const restricted = environment.restricted;
  return (
    <ModalDialog
      labelledBy={titleId}
      describedBy={descriptionId}
      dismissible={!busy}
      returnFocusRef={triggerRef}
      wide
      onClose={onClose}
    >
      <Heading id={titleId} size="lg" fontWeight="extrabold">
        {m.access_title({ name: environment.name })}
      </Heading>
      <Text id={descriptionId} fontSize="sm" color="fg.muted" mt="2">
        {m.access_description()}
      </Text>
      {error && (
        <styled.div mt="3">
          <ErrorAlert error={error} onDismiss={dismiss} />
        </styled.div>
      )}
      <styled.fieldset mt="4" disabled={busy}>
        <styled.legend fontWeight="semibold" fontSize="sm" mb="2">
          {m.access_who()}
        </styled.legend>
        <VStack alignItems="stretch" gap="2">
          {(
            [
              [false, m.access_everyone()],
              [true, m.access_chosen()],
            ] as const
          ).map(([value, label]) => (
            <styled.label key={String(value)} display="flex" alignItems="center" gap="2">
              <input
                type="radio"
                name="access-scope"
                checked={restricted === value}
                onChange={() => void restrict(value)}
              />
              <Text fontSize="sm">{label}</Text>
            </styled.label>
          ))}
        </VStack>
      </styled.fieldset>
      {restricted && (
        <VStack alignItems="stretch" gap="2" mt="4" data-testid="access-members">
          {members.map((member) => {
            const selectId = `access-${member.device_id}`;
            return (
              <HStack key={member.device_id} justify="space-between" gap="3">
                <styled.label htmlFor={selectId} fontSize="sm" truncate>
                  {member.name || member.fingerprint}
                  {member.self ? ` ${m.access_you()}` : ""}
                </styled.label>
                <styled.select
                  id={selectId}
                  value={levelOf(member, resource)}
                  disabled={busy}
                  onChange={(event) => {
                    const next = event.target.value;
                    if (isOneOf(levels, next)) void setLevel(member, next);
                  }}
                  h="32px"
                  px="2"
                  color="fg.default"
                  bg="bg.muted"
                  borderWidth="1px"
                  borderColor="border.default"
                  borderRadius="md"
                  fontSize="sm"
                >
                  <option value="none">{m.access_none()}</option>
                  <option value="viewer">{m.access_viewer()}</option>
                  <option value="editor">{m.access_editor()}</option>
                </styled.select>
              </HStack>
            );
          })}
        </VStack>
      )}
      <HStack justify="end" mt="6">
        <Button variant="outline" disabled={busy} onClick={onClose}>
          {m.access_done()}
        </Button>
      </HStack>
    </ModalDialog>
  );
}
