import type { ReactNode } from "react";
import { Cpu } from "lucide-react";
import { Box, HStack, VStack, styled } from "styled-system/jsx";
import { Button, Heading, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { useDeviceIdentity } from "./use-membership";
import { List } from "../../components/list";
import { m } from "../../paraglide/messages";

/**
 * This device's keys, as `enbu identity show` prints them, and the hardware
 * check of `enbu doctor`.
 */
export function DevicePanel({ repoPath }: { repoPath: string }) {
  const { info, diagnosis, busy, error, dismiss, diagnose } = useDeviceIdentity(repoPath);

  return (
    <Box mt="8">
      <Heading as="h3" size="md" fontWeight="bold" mb="3">
        {m.device_title()}
      </Heading>
      {error && (
        <Box mb="3">
          <ErrorAlert error={error} onDismiss={dismiss} />
        </Box>
      )}
      {info && (
        <List>
          <Field label={m.device_fingerprint()} mono>
            {info.fingerprint}
          </Field>
        </List>
      )}
      {info && (
        <styled.details mt="2" fontSize="sm">
          <styled.summary cursor="pointer" color="fg.muted">
            {m.device_details()}
          </styled.summary>
          <List>
            <Field label={m.device_algorithm()}>{info.algorithm}</Field>
            <Field label={m.device_backend()}>{info.backend}</Field>
            {info.device && <Field label={m.device_hardware()}>{info.device}</Field>}
            <Field label={m.device_recipient()} mono>
              {info.recipient}
            </Field>
          </List>
        </styled.details>
      )}
      {diagnosis && (
        <VStack role="status" alignItems="stretch" gap="1" mt="3" fontSize="sm">
          <Text>
            {diagnosis.available
              ? m.device_hardwareAvailable({ backend: diagnosis.backend })
              : diagnosis.denied
                ? m.device_hardwareDenied({ backend: diagnosis.backend })
                : m.device_hardwareUnavailable({ backend: diagnosis.backend })}
          </Text>
          <Text>
            {diagnosis.fallback_available
              ? m.device_keyringAvailable()
              : diagnosis.keyring_locked
                ? m.device_keyringLocked()
                : m.device_keyringUnavailable()}
          </Text>
        </VStack>
      )}
      <HStack mt="3" gap="2" flexWrap="wrap">
        <Button size="sm" variant="ghost" disabled={busy} onClick={() => void diagnose()}>
          <Cpu size={14} aria-hidden="true" />
          {m.device_diagnose()}
        </Button>
      </HStack>
    </Box>
  );
}

function Field({ label, mono, children }: { label: string; mono?: boolean; children: ReactNode }) {
  return (
    <Box
      display="grid"
      gridTemplateColumns={{ base: "1fr", sm: "minmax(140px,.4fr) minmax(0,1.6fr)" }}
      gap={{ base: "1", sm: "4" }}
      px="4"
      py="3"
      borderBottomWidth="1px"
      borderColor="border.default"
      _last={{ borderBottomWidth: "0" }}
    >
      <Text fontSize="sm" color="fg.muted">
        {label}
      </Text>
      <Text fontSize="sm" fontFamily={mono ? "mono" : undefined} wordBreak="break-all">
        {children}
      </Text>
    </Box>
  );
}
