import { useId, useState } from "react";
import { KeyRound } from "lucide-react";
import { HStack, VStack, styled } from "styled-system/jsx";
import { Button, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type { ExposedDevice, ExposedValue } from "../../lib/types";
import { m } from "../../paraglide/messages";

/**
 * The values a device that lost access could read, which `enbu history
 * exposed` lists. Working them out reads the whole history, so it waits for
 * the button.
 */
export function ExposedSection({ env }: { env: string }) {
  const [values, setValues] = useState<ExposedValue[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<DisplayError | null>(null);
  const titleId = useId();

  async function check() {
    setBusy(true);
    setError(null);
    try {
      setValues(await backend.ExposedValues(env));
    } catch (err) {
      setError(toDisplayError(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <styled.section aria-labelledby={titleId} mt="6">
      <VStack alignItems="stretch" gap="2">
        <HStack justify="space-between" gap="3">
          <HStack gap="2" minW="0">
            <KeyRound size={15} aria-hidden="true" />
            <Text id={titleId} fontWeight="semibold">
              {m.history_exposedTitle()}
            </Text>
          </HStack>
          <Button size="sm" variant="outline" loading={busy} onClick={() => void check()}>
            {m.history_exposedCheck()}
          </Button>
        </HStack>
        <Text fontSize="sm" color="fg.muted">
          {m.history_exposedDescription()}
        </Text>
        {error && <ErrorAlert error={error} onDismiss={() => setError(null)} />}
        {values !== null &&
          (values.length === 0 ? (
            <Text fontSize="sm" data-testid="exposed-none">
              {m.history_exposedNone()}
            </Text>
          ) : (
            <>
              <Text fontSize="sm">{m.history_exposedFound()}</Text>
              <styled.ul
                data-testid="exposed-values"
                listStyle="none"
                p="3"
                bg="bg.muted"
                borderRadius="lg"
                fontSize="sm"
              >
                {values.map((value) => (
                  <styled.li key={`${value.file}\u0000${value.variable ?? ""}`} py="1">
                    <styled.span fontFamily="mono">
                      {value.variable ? `${value.file}  ${value.variable}` : value.file}
                    </styled.span>{" "}
                    <styled.span color="fg.muted">
                      {value.devices.map(deviceLabel).join(", ")}
                    </styled.span>
                  </styled.li>
                ))}
              </styled.ul>
            </>
          ))}
      </VStack>
    </styled.section>
  );
}

function deviceLabel(device: ExposedDevice) {
  const name = device.name ? `${device.name} ${device.fingerprint}` : device.fingerprint;
  return device.member ? m.history_exposedNoAccess({ name }) : m.history_exposedRemoved({ name });
}
