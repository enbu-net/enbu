import { useEffect, useRef, useState, type ReactNode } from "react";
import { AlertCircle, CheckCircle2, KeyRound, Lock } from "lucide-react";
import { Box, VStack } from "../../styled-system/jsx";
import { Text } from "./ui";
import { onProgress } from "../lib/platform";
import type { ProgressStep } from "../lib/types";
import { m } from "../paraglide/messages";

export type TransferOperation = "add" | "push" | "pull" | "delete";

/** Which way the current step moves data: to the registry, from it, or on this device. */
export type TransferDirection = "upload" | "download" | "local";

const DEFAULT_STEPS: Record<TransferOperation, string[]> = {
  add: ["pull_recipients", "pull_secrets", "encrypt", "push"],
  push: ["pull_secrets", "encrypt", "push"],
  pull: ["pull_secrets", "decrypt", "write"],
  delete: ["pull_recipients", "pull_secrets", "encrypt", "push"],
};

// The label of each progress step the backend reports.
const stepLabels: Record<string, () => string> = {
  pull_recipients: m.transfer_steps_pull_recipients,
  pull_secrets: m.transfer_steps_pull_secrets,
  encrypt: m.transfer_steps_encrypt,
  push: m.transfer_steps_push,
  decrypt: m.transfer_steps_decrypt,
  write: m.transfer_steps_write,
  reencrypt: m.transfer_steps_reencrypt,
};

/** The label of a step, or "" for a step without one. */
export function stepLabel(step: string | undefined): string {
  return step && step in stepLabels ? stepLabels[step]() : "";
}

export function transferTitle(operation: TransferOperation): string {
  switch (operation) {
    case "add":
      return m.transfer_addTitle();
    case "push":
      return m.transfer_pushTitle();
    case "pull":
      return m.transfer_pullTitle();
    default:
      return m.transfer_deleteTitle();
  }
}

export function transferDirection(step: string | undefined): TransferDirection {
  if (step === "push" || step === "reencrypt") return "upload";
  if (step === "pull_secrets" || step === "pull_recipients") return "download";
  return "local";
}

/** Whether a step works on this device alone (the "local" direction of a known step). */
export function isLocalStep(step: string | undefined): boolean {
  return step === "encrypt" || step === "decrypt" || step === "write";
}

/**
 * The backend's progress events for an operation; without them, the steps the
 * operation usually goes through, one every 1.2 seconds.
 */
export function useTransferProgress(open: boolean, operation: TransferOperation | null) {
  const [currentStep, setCurrentStep] = useState<ProgressStep | null>(null);
  const [isDone, setIsDone] = useState(false);
  const isDoneRef = useRef(false);
  isDoneRef.current = isDone;

  useEffect(() => {
    if (!open || !operation) {
      setCurrentStep(null);
      setIsDone(false);
      isDoneRef.current = false;
      return;
    }
    let hasRealEvents = false;
    const unsubscribe = onProgress((step) => {
      hasRealEvents = true;
      setCurrentStep(step);
      if (step.status === "done") setIsDone(true);
    });
    const fallbackSteps = DEFAULT_STEPS[operation];
    let stepIdx = 0;
    const timer = setInterval(() => {
      if (hasRealEvents || isDoneRef.current || stepIdx >= fallbackSteps.length - 1) return;
      stepIdx++;
      setCurrentStep({ op: operation, step: fallbackSteps[stepIdx], status: "start" });
    }, 1200);
    setCurrentStep({ op: operation, step: fallbackSteps[0], status: "start" });
    return () => {
      unsubscribe();
      clearInterval(timer);
    };
  }, [open, operation]);

  return { currentStep, isDone };
}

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

/** The packet that moves between the ends: a key for the recipients, else a lock. */
export function TransferPacket({ direction, keys }: { direction: TransferDirection; keys: boolean }) {
  const Icon = keys ? KeyRound : Lock;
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
        <Icon size={16} style={{ color: "var(--colors-accent-default)" }} />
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
