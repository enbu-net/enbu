import { useEffect, type ReactNode } from "react";
import { Box, VStack } from "styled-system/jsx";
import { Heading, Spinner, Text } from "../../components/ui";

import { m } from "../../paraglide/messages";

/** How often a device waiting for approval asks again, in milliseconds. */
export const approvalPollInterval = 5000;

/**
 * Shown while this device waits for an admin. It asks again on its own, so
 * the dashboard opens as soon as the admin approves; nobody has to press
 * anything.
 */
export function PendingApproval({
  fingerprint,
  onCheck,
  children,
}: {
  fingerprint: string;
  onCheck: () => void | Promise<void>;
  /** A failed check, shown while the device keeps waiting. */
  children?: ReactNode;
}) {
  useEffect(() => {
    // The next check waits for the previous answer, so a slow storage never
    // has two checks in flight.
    let stopped = false;
    let timer: ReturnType<typeof setTimeout>;
    const schedule = () => {
      timer = setTimeout(async () => {
        try {
          await onCheck();
        } finally {
          if (!stopped) schedule();
        }
      }, approvalPollInterval);
    };
    schedule();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [onCheck]);
  return (
    <VStack gap="4" alignItems="stretch" maxW="540px" mx="auto" py="8">
      <Heading as="h2" size="xl" fontWeight="extrabold">
        {m.init_pendingTitle()}
      </Heading>
      <Text>{m.init_pendingHint()}</Text>
      {children}
      {fingerprint && (
        <Box
          p="3"
          bg="bg.muted"
          borderRadius="md"
          fontFamily="mono"
          fontSize="lg"
          textAlign="center"
          aria-label={m.device_fingerprint()}
        >
          {fingerprint}
        </Box>
      )}
      <Box display="flex" alignItems="center" gap="2" role="status">
        <Spinner size="sm" aria-hidden="true" />
        <Text fontSize="sm" color="fg.muted">
          {m.init_waiting()}
        </Text>
      </Box>
    </VStack>
  );
}
