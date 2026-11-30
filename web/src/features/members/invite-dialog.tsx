import { useEffect, useId, useState, type RefObject } from "react";
import { HStack, VStack } from "styled-system/jsx";
import { Button, Heading, Spinner, Text } from "../../components/ui";
import { CopyField } from "../../components/copy-field";
import { ErrorAlert } from "../../components/error-alert";
import { ModalDialog } from "../../components/modal-dialog";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { m } from "../../paraglide/messages";

/** The invite code an admin sends a new member, and what happens next. */
export function InviteDialog({
  open,
  triggerRef,
  onClose,
}: {
  open: boolean;
  triggerRef?: RefObject<HTMLElement | null>;
  onClose: () => void;
}) {
  const titleId = useId();
  const descriptionId = useId();
  const [code, setCode] = useState("");
  const [error, setError] = useState<DisplayError | null>(null);

  useEffect(() => {
    if (!open) return;
    let current = true;
    backend
      .InviteCode()
      .then((value) => current && setCode(value))
      .catch((err: unknown) => current && setError(toDisplayError(err)));
    return () => {
      current = false;
      // A failure or code from this opening must not show at the next one.
      setCode("");
      setError(null);
    };
  }, [open]);

  if (!open) return null;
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
