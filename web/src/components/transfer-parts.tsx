import type { ReactNode } from "react";
import { AlertCircle, CheckCircle2, Lock } from "lucide-react";
import { Box, VStack } from "../../styled-system/jsx";
import { Text } from "./ui";
import type { TransferDirection } from "./transfer-progress";

/** One end of the transfer: this device or the registry, lit while it works. */
export function TransferNode({
  active,
  grown = false,
  label,
  children,
}: {
  active: boolean;
  grown?: boolean;
  label: string;
  children: ReactNode;
}) {
  return (
    <VStack gap="2" zIndex="2">
      <Box
        w="64px"
        h="64px"
        borderRadius="full"
        bg="bg.subtle"
        borderWidth="2px"
        borderColor={active ? "accent.default" : "border.default"}
        boxShadow={active ? "0 0 16px var(--colors-accent-default)" : "none"}
        display="flex"
        alignItems="center"
        justifyContent="center"
        style={{
          transition: "all 0.3s ease",
          color: active ? "var(--colors-accent-default)" : "var(--colors-fg-muted)",
          transform: grown ? "scale(1.08)" : "scale(1)",
        }}
      >
        {children}
      </Box>
      <Text fontSize="sm" fontWeight="bold" color="fg.muted">
        {label}
      </Text>
    </VStack>
  );
}

const packetAnimation: Record<TransferDirection, string> = {
  download: "transfer-left 1.4s ease-in-out infinite",
  upload: "transfer-right 1.4s ease-in-out infinite",
  local: "pulse-packet 1.2s ease-in-out infinite",
};

/** The packet that moves between the ends: a lock. */
export function TransferPacket({ direction }: { direction: TransferDirection }) {
  return (
    <Box
      data-transfer-direction={direction}
      position="absolute"
      top="calc(50% - 16px)"
      left="50%"
      style={{ animation: packetAnimation[direction] }}
    >
      <Box
        w="40px"
        h="32px"
        bg="bg.surface"
        borderWidth="2px"
        borderColor="accent.default"
        borderRadius="md"
        boxShadow="0 0 12px var(--colors-accent-default)"
        display="flex"
        alignItems="center"
        justifyContent="center"
      >
        <Lock size={16} style={{ color: "var(--colors-accent-default)" }} />
      </Box>
    </Box>
  );
}

/** Where the packet was: a check once done, an alert on a failure. */
export function TransferResult({ failed }: { failed: boolean }) {
  return (
    <Box
      position="absolute"
      top="50%"
      left="50%"
      style={{ transform: "translate(-50%, -50%)" }}
      zIndex="10"
    >
      {failed ? (
        <AlertCircle size={38} style={{ color: "var(--colors-status-danger)" }} />
      ) : (
        <CheckCircle2 size={38} style={{ color: "var(--colors-accent-default)" }} />
      )}
    </Box>
  );
}

export const transferKeyframes = `
  @keyframes transfer-right {
    0% { left: 64px; opacity: 0; transform: translate(-50%, 0) scale(0.6); }
    15% { opacity: 1; transform: translate(-50%, 0) scale(1); }
    85% { opacity: 1; transform: translate(-50%, 0) scale(1); }
    100% { left: calc(100% - 64px); opacity: 0; transform: translate(-50%, 0) scale(0.6); }
  }
  @keyframes transfer-left {
    0% { left: calc(100% - 64px); opacity: 0; transform: translate(-50%, 0) scale(0.6); }
    15% { opacity: 1; transform: translate(-50%, 0) scale(1); }
    85% { opacity: 1; transform: translate(-50%, 0) scale(1); }
    100% { left: 64px; opacity: 0; transform: translate(-50%, 0) scale(0.6); }
  }
  @keyframes pulse-packet {
    0% { transform: translate(-50%, 0) scale(0.95); opacity: 0.7; }
    50% { transform: translate(-50%, 0) scale(1.1); opacity: 1; }
    100% { transform: translate(-50%, 0) scale(0.95); opacity: 0.7; }
  }
`;
