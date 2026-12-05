import { useId } from "react";
import { Cloud, User } from "lucide-react";
import { Box, HStack, VStack } from "../../styled-system/jsx";
import { Button, Text } from "./ui";
import { ModalDialog } from "./modal-dialog";
import { formatDisplayError, type DisplayError } from "../lib/app-error";
import { m } from "../paraglide/messages";
import { TransferNode, TransferPacket, TransferResult, transferKeyframes } from "./transfer-parts";
import { isLocalStep, stepLabel, transferDirection, transferTitle, type TransferOperation } from "./transfer-progress";
import { useTransferProgress } from "./use-transfer-progress";

interface TransferModalProps {
  open: boolean;
  operation: TransferOperation | null;
  error?: DisplayError | null | undefined;
  onClose: () => void;
}

/** Shows an operation's data moving between this device and the registry, step by step. */
export function TransferModal({ open, operation, error, onClose }: TransferModalProps) {
  const { currentStep, isDone } = useTransferProgress(open, operation);
  const titleId = useId();
  if (!open || operation === null) return null;

  const stepType = currentStep?.step;
  const direction = transferDirection(stepType);
  const isLocal = isLocalStep(stepType);
  const statusText = error
    ? formatDisplayError(error)
    : isDone
      ? m.transfer_done()
      : stepLabel(stepType) || m.common_loading();
  const statusColor = error
    ? "var(--colors-status-danger)"
    : isDone
      ? "var(--colors-accent-default)"
      : "var(--colors-fg-default)";

  return (
    <ModalDialog labelledBy={titleId} wide blur onClose={onClose}>
      <Box display="flex" flexDirection="column" alignItems="center" gap="6">
        <HStack justify="space-between" w="100%" px="2">
          <Text
            id={titleId}
            fontSize="sm"
            fontWeight="extrabold"
            textTransform="uppercase"
            letterSpacing="wider"
            color="fg.muted"
          >
            {transferTitle(operation)}
          </Text>
        </HStack>
        <Box
          position="relative"
          w="100%"
          h="140px"
          display="flex"
          alignItems="center"
          justifyContent="space-between"
          px="8"
        >
          {/* The track runs between the centers of the two ends. */}
          <Box
            position="absolute"
            top="50%"
            left="64px"
            right="64px"
            h="2px"
            borderColor="border.default"
            style={{
              background:
                "repeating-linear-gradient(90deg, currentColor 0, currentColor 5px, transparent 5px, transparent 10px)",
              opacity: 0.3,
              transform: "translateY(-50%)",
            }}
          />
          <TransferNode
            active={direction === "upload" || isLocal}
            grown={isLocal}
            label={m.transfer_you()}
          >
            <User size={30} />
          </TransferNode>
          {!error && !isDone && (
            <TransferPacket direction={direction} />
          )}
          {(isDone || error) && <TransferResult failed={!!error} />}
          <TransferNode active={direction === "download"} label={m.transfer_registry()}>
            <Cloud size={30} />
          </TransferNode>
        </Box>
        <VStack gap="1" textAlign="center" minH="40px" justify="center">
          <Text fontSize="md" fontWeight="bold" style={{ color: statusColor }}>
            {statusText}
          </Text>
          {error && (
            <Button type="button" variant="outline" onClick={onClose}>
              {m.common_close()}
            </Button>
          )}
        </VStack>
        <style>{transferKeyframes}</style>
      </Box>
    </ModalDialog>
  );
}
