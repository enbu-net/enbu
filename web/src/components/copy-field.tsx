import { Check, Copy } from "lucide-react";
import { Box, HStack, VStack } from "styled-system/jsx";
import { Button, Text } from "./ui";
import { useCopy } from "./use-copy";
import { m } from "../paraglide/messages";

/**
 * Text a person sends to someone else, such as an invite code or a
 * fingerprint, with a button that copies it.
 */
export function CopyField({ value, label }: { value: string; label: string }) {
  const { copied, failed, copy } = useCopy(value);
  return (
    <VStack gap="1" alignItems="stretch">
      <HStack gap="2" alignItems="stretch">
      <Box
        flex="1"
        minW="0"
        p="3"
        bg="bg.muted"
        borderRadius="md"
        fontFamily="mono"
        fontSize="sm"
        overflowWrap="anywhere"
        aria-label={label}
      >
        {value}
      </Box>
      <Button
        variant="outline"
        h="auto"
        aria-label={copied ? m.common_copied() : `${m.common_copy()}: ${label}`}
        onClick={() => void copy()}
      >
        {copied ? <Check size={14} aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
        <Text as="span" fontSize="sm">
          {copied ? m.common_copied() : m.common_copy()}
        </Text>
      </Button>
      </HStack>
      <Text role="status" fontSize="sm" color="status.danger">
        {failed ? m.common_copyFailed() : ""}
      </Text>
    </VStack>
  );
}
