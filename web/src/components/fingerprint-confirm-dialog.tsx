import { type ReactNode, type RefObject, useId, useState } from "react";
import { Box, HStack, VStack, styled } from "styled-system/jsx";
import { hstack } from "styled-system/patterns";
import { UserCheck } from "lucide-react";
import { Button, Heading, Input, Text } from "./ui";
import { m } from "../paraglide/messages";
import { ModalDialog } from "./modal-dialog";

/**
 * Asks an admin to compare a device's fingerprint with the one shown on that
 * device before trusting it. Approving needs an explicit acknowledgement, so a
 * stray Enter cannot grant access to every secret.
 */
export function FingerprintConfirmDialog(props: FingerprintConfirmProps & { open: boolean }) {
  // Closing unmounts the body, so the next opening starts unacknowledged.
  return props.open ? <FingerprintConfirmBody {...props} /> : null;
}

type FingerprintConfirmProps = {
  title: string;
  fingerprint: string;
  warning: string;
  acknowledgeLabel: string;
  cancelLabel: string;
  confirmLabel: string;
  loading: boolean;
  triggerRef?: RefObject<HTMLElement | null>;
  onClose: () => void;
  onConfirm: () => void | Promise<void>;
  /** More to decide before confirming, shown below the fingerprint. */
  children?: ReactNode;
  /**
   * Set when the admin pastes the fingerprint the device's owner sent them
   * instead of ticking acknowledgeLabel: enbu compares, not the eye.
   */
  pasteLabel?: string;
};

function FingerprintConfirmBody({
  title,
  fingerprint,
  warning,
  acknowledgeLabel,
  cancelLabel,
  confirmLabel,
  loading,
  triggerRef,
  onClose,
  onConfirm,
  children,
  pasteLabel,
}: FingerprintConfirmProps) {
  const titleId = useId();
  const warningId = useId();
  const pasteId = useId();
  const pasteStatusId = useId();
  const [acknowledged, setAcknowledged] = useState(false);
  const [pasted, setPasted] = useState("");

  const matches = pasted !== "" && sameFingerprint(pasted, fingerprint);
  // Only once a whole fingerprint is typed, so a slow typist sees no error.
  const mismatch =
    !matches && plainFingerprint(pasted).length >= plainFingerprint(fingerprint).length;
  const ready = pasteLabel ? matches : acknowledged;

  return (
    <ModalDialog
      labelledBy={titleId}
      describedBy={warningId}
      dismissible={!loading}
      returnFocusRef={triggerRef}
      wide
      onClose={onClose}
    >
      <Heading id={titleId} size="lg" fontWeight="extrabold">
        {title}
      </Heading>
      <Box
        mt="4"
        p="4"
        bg="bg.muted"
        borderRadius="lg"
        fontFamily="mono"
        fontSize="lg"
        textAlign="center"
        letterSpacing="wider"
        data-testid="fingerprint"
      >
        {fingerprint}
      </Box>
      {children}
      <Text id={warningId} mt="3" fontSize="sm" color="fg.muted">
        {warning}
      </Text>
      {pasteLabel ? (
        <VStack alignItems="stretch" gap="1" mt="4">
          <styled.label htmlFor={pasteId} fontSize="sm" fontWeight="semibold">
            {pasteLabel}
          </styled.label>
          <Input
            id={pasteId}
            value={pasted}
            disabled={loading}
            autoComplete="off"
            spellCheck={false}
            fontFamily="mono"
            onChange={(event) => setPasted(event.target.value)}
            aria-describedby={pasteStatusId}
            aria-invalid={mismatch || undefined}
            h="auto"
            minH="38px"
            borderColor="border.default"
            borderRadius="md"
          />
          <Text
            id={pasteStatusId}
            fontSize="sm"
            role="status"
            color={matches ? "fg.default" : "fg.muted"}
          >
            {matches ? acknowledgeLabel : mismatch ? m.members_fingerprintMismatch() : ""}
          </Text>
        </VStack>
      ) : (
        <label className={hstack({ mt: "4", gap: "2", alignItems: "start", fontSize: "sm" })}>
          <input
            type="checkbox"
            checked={acknowledged}
            disabled={loading}
            onChange={(event) => setAcknowledged(event.target.checked)}
          />
          {acknowledgeLabel}
        </label>
      )}
      <HStack justify="end" gap="2" mt="6">
        <Button type="button" variant="ghost" disabled={loading} onClick={onClose}>
          {cancelLabel}
        </Button>
        <Button
          type="button"
          bg="accent.default"
          color="accent.fg"
          loading={loading}
          disabled={!ready}
          onClick={() => void onConfirm()}
        >
          <UserCheck size={15} aria-hidden="true" />
          {confirmLabel}
        </Button>
      </HStack>
    </ModalDialog>
  );
}

/** A fingerprint without case, spaces or separators, as people copy it. */
function plainFingerprint(value: string): string {
  return value.toLowerCase().replace(/[^0-9a-z]/g, "");
}

/** Fingerprints match whatever case, spaces or dashes a chat app added. */
export function sameFingerprint(a: string, b: string): boolean {
  return plainFingerprint(a) !== "" && plainFingerprint(a) === plainFingerprint(b);
}
