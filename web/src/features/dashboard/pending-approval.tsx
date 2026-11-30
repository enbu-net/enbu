import { useEffect } from "react";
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
}: {
  fingerprint: string;
  onCheck: () => void | Promise<void>;
}) {
  useEffect(() => {
    const timer = setInterval(() => void onCheck(), approvalPollInterval);
    return () => clearInterval(timer);
  }, [onCheck]);
  return (
    <VStack gap="4" alignItems="stretch" maxW="540px" mx="auto" py="8">
      <Heading as="h2" size="xl" fontWeight="extrabold">
        {m.init_pendingTitle()}
      </Heading>
      <Text>{m.init_pendingHint()}</Text>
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
