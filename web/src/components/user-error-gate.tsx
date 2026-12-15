import { Component, useState, useSyncExternalStore, type ErrorInfo, type ReactNode } from "react";
import { AlertCircle, X } from "lucide-react";
import { Box, HStack } from "../../styled-system/jsx";
import { Button, Text } from "./ui";
import { formatDisplayError, type DisplayError } from "../lib/app-error";
import { m } from "../paraglide/messages";
import { createErrorReports } from "./error-reports";

export function UserErrorGate({ children }: { children: ReactNode }) {
  const [reports] = useState(createErrorReports);
  const error = useSyncExternalStore(reports.subscribe, reports.getSnapshot);

  return (
    <RenderErrorBoundary
      onError={reports.report}
      fallback={<GlobalError error={error} onDismiss={() => window.location.reload()} />}
    >
      {error && <GlobalError error={error} onDismiss={reports.dismiss} />}
      {children}
    </RenderErrorBoundary>
  );
}

function GlobalError({
  error,
  onDismiss,
}: {
  error: DisplayError | null;
  onDismiss?: () => void;
}) {
  if (!error) return null;
  return (
    <Box
      role="alert"
      position="fixed"
      top="4"
      left="50%"
      transform="translateX(-50%)"
      zIndex="2000"
      w="calc(100% - 2rem)"
      maxW="600px"
      p="4"
      borderWidth="1px"
      borderColor="status.danger"
      borderRadius="lg"
      bg="status.dangerMuted"
      boxShadow="lg"
    >
      <HStack gap="3">
        <AlertCircle size={18} aria-hidden="true" />
        <Text flex="1" fontSize="sm">
          {formatDisplayError(error)}
        </Text>
        {onDismiss && (
          <Button
            variant="ghost"
            w="28px"
            h="28px"
            p="0"
            aria-label={m.common_close()}
            onClick={onDismiss}
          >
            <X size={14} />
          </Button>
        )}
      </HStack>
    </Box>
  );
}

class RenderErrorBoundary extends Component<
  {
    children: ReactNode;
    fallback: ReactNode;
    onError: (error: unknown) => void;
  },
  { failed: boolean }
> {
  override state = { failed: false };

  static getDerivedStateFromError(): { failed: boolean } {
    return { failed: true };
  }

  override componentDidCatch(error: Error, info: ErrorInfo): void {
    console.error("React render error", error, info);
    this.props.onError(error);
  }

  override render(): ReactNode {
    return this.state.failed ? this.props.fallback : this.props.children;
  }
}
