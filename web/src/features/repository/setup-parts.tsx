import { useEffect, useRef, useState, type ReactNode } from "react";
import { Box, VStack, styled } from "styled-system/jsx";
import { Button, Heading, Input, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { PageCenter } from "../../components/layout";
import { type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type { InitResult } from "../../lib/types";
import { m } from "../../paraglide/messages";

export function SetupScreen({
  title,
  description,
  error,
  onDismissError,
  children,
}: {
  title: string;
  description?: string;
  error: DisplayError | null;
  onDismissError: () => void;
  children: ReactNode;
}) {
  return (
    <PageCenter>
      <VStack gap={5} w="full" maxW="540px" alignItems="stretch">
        <Box>
          <Heading as="h1" size="2xl" fontWeight="extrabold" mb={description ? 2 : 0}>
            {title}
          </Heading>
          {description && <Text color="fg.muted">{description}</Text>}
        </Box>
        {error && <ErrorAlert error={error} onDismiss={onDismissError} />}
        {children}
      </VStack>
    </PageCenter>
  );
}

export const primaryButton = {
  bg: "accent.default",
  color: "accent.fg",
  fontWeight: "semibold",
  _disabled: { opacity: 0.5, cursor: "not-allowed" },
} as const;

/** The name this device asks to join under, starting from the suggested one. */
export function useDeviceName() {
  const [name, setName] = useState("");
  const edited = useRef(false);
  useEffect(() => {
    void backend
      .SuggestDeviceName()
      .then((suggested) => {
        if (!edited.current) setName(suggested);
      })
      .catch(() => {});
  }, []);
  const change = (value: string) => {
    edited.current = true;
    setName(value);
  };
  return [name, change] as const;
}

export function DeviceNameField({
  value,
  onChange,
}: {
  value: string;
  onChange: (value: string) => void;
}) {
  return (
    <VStack alignItems="stretch" gap="1">
      <styled.label htmlFor="init-device-name" fontSize="sm" fontWeight="semibold">
        {m.init_deviceName()}
      </styled.label>
      <Input
        id="init-device-name"
        value={value}
        maxLength={64}
        onChange={(e) => onChange(e.target.value)}
        h="auto"
        minH="38px"
        borderColor="border.default"
        borderRadius="md"
      />
      <Text fontSize="sm" color="fg.muted">
        {m.init_deviceNameHint()}
      </Text>
    </VStack>
  );
}

/** What the person does next after founding, joining or replacing the trust root. */
export function InitDone({
  result,
  onContinue,
}: {
  result: InitResult;
  onContinue: () => Promise<void>;
}) {
  const ghcr = result.storage.startsWith("oci://ghcr.io/")
    ? result.storage.slice("oci://ghcr.io/".length).split("/")
    : null;
  return (
    <SetupScreen
      title={result.founded ? m.init_foundedTitle() : m.init_title()}
      error={null}
      onDismissError={() => {}}
    >
      {result.replaced_genesis && (
        <Text fontSize="sm">{m.init_replacedGenesis({ was: result.replaced_genesis })}</Text>
      )}
      {result.founded && (
        <Text>
          {ghcr && ghcr.length >= 2
            ? m.init_ghcrHint({ owner: ghcr[0], pkg: ghcr.slice(1).join("/") })
            : m.init_inviteNext()}
        </Text>
      )}
      <Button {...primaryButton} onClick={() => void onContinue()}>
        {m.init_continue()}
      </Button>
    </SetupScreen>
  );
}

export function Command({ children }: { children: string }) {
  return (
    <styled.pre
      p="3"
      bg="bg.muted"
      borderRadius="md"
      fontFamily="mono"
      fontSize="sm"
      overflowX="auto"
    >
      {children}
    </styled.pre>
  );
}
