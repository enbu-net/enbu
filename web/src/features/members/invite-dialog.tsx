import { useId, type RefObject } from "react";
import { HStack, VStack } from "styled-system/jsx";
import { Button, Heading, Spinner, Text } from "../../components/ui";
import { CopyField } from "../../components/copy-field";
import { ErrorAlert } from "../../components/error-alert";
import { ModalDialog } from "../../components/modal-dialog";
import { m } from "../../paraglide/messages";
import { useInviteCode } from "./use-membership";

/** The invite code an admin sends a new member, and what happens next. */
export function InviteDialog({
  open,
  ...props
}: {
  open: boolean;
  triggerRef?: RefObject<HTMLElement | null>;
  onClose: () => void;
}) {
  // Closing unmounts the body, so a code or failure never shows at the next opening.
  return open ? <InviteBody {...props} /> : null;
}

function InviteBody({
  triggerRef,
  onClose,
}: {
  triggerRef?: RefObject<HTMLElement | null>;
  onClose: () => void;
}) {
  const titleId = useId();
  const descriptionId = useId();
  const { data: code, error } = useInviteCode();

  return (
    <ModalDialog
      labelledBy={titleId}
      describedBy={descriptionId}
      returnFocusRef={triggerRef}
      wide
      onClose={onClose}
    >
      <Heading id={titleId} size="lg" fontWeight="extrabold">
        {m.invite_title()}
      </Heading>
      <VStack alignItems="stretch" gap="3" mt="4">
        <Text id={descriptionId} fontSize="sm">
          {m.invite_description()}
        </Text>
        {error ? (
          <ErrorAlert error={error} />
        ) : code ? (
          <CopyField value={code} label={m.invite_code()} />
        ) : (
          <HStack role="status" gap="2">
            <Spinner size="sm" aria-hidden="true" />
            <Text color="fg.muted">{m.common_loading()}</Text>
          </HStack>
        )}
        <Text fontSize="sm" color="fg.muted">
          {m.invite_next()}
        </Text>
      </VStack>
      <HStack justify="end" mt="6">
        <Button type="button" onClick={onClose}>
          {m.common_close()}
        </Button>
      </HStack>
    </ModalDialog>
  );
}
