import { useState } from "react";
import { Check, Copy } from "lucide-react";
import { Box, HStack } from "styled-system/jsx";
import { Button, Text } from "./ui";
import { writeClipboard } from "../lib/platform";
import { m } from "../paraglide/messages";

/**
 * Text a person sends to someone else, such as an invite code or a
 * fingerprint, with a button that copies it.
 */
export function CopyField({ value, label }: { value: string; label: string }) {
  const [copied, setCopied] = useState(false);
  return (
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
        onClick={async () => {
          try {
            await writeClipboard(value);
            setCopied(true);
          } catch {
            setCopied(false);
          }
        }}
      >
        {copied ? <Check size={14} aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
        <Text as="span" fontSize="sm">
          {copied ? m.common_copied() : m.common_copy()}
        </Text>
      </Button>
    </HStack>
  );
}
