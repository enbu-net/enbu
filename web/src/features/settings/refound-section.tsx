import { useId, useState } from "react";
import { VStack, styled } from "styled-system/jsx";
import { Alert, Button, Input, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import type { ControlUsage, RefoundResult } from "../../lib/types";
import { m } from "../../paraglide/messages";
import { usagePercent } from "./control-usage";
import { Section } from "./section";
import { useRefound } from "./use-settings-backend";

/** How full the member history is, and the way to start the workspace over before it fills up. */
export function RefoundSection({ usage }: { usage: ControlUsage | undefined }) {
  const id = useId();
  const [storage, setStorage] = useState("");
  const [confirmed, setConfirmed] = useState(false);
  const [done, setDone] = useState<RefoundResult | null>(null);
  const { busy, error, setError, refound } = useRefound();
  async function submit(event: React.SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!confirmed) return;
    setDone(null);
    const result = await refound(storage.trim());
    if (!result) return;
    setDone(result);
    setStorage("");
    setConfirmed(false);
  }
  return (
    <Section title={m.storage_refoundTitle()}>
      {usage && (
        <Text fontSize="sm" mb="2">
          {m.storage_usage({
            percent: String(usagePercent(usage)),
            controls: String(usage.controls),
          })}
        </Text>
      )}
      {usage?.near_limit && <NearLimitAlert text={m.storage_nearLimit()} />}
      <Text fontSize="sm" color="fg.muted">
        {m.storage_refoundDescription()}
      </Text>
      {error && <ErrorAlert error={error} onDismiss={() => setError(null)} />}
      {done && <RefoundDone result={done} />}
      <styled.form onSubmit={(event) => void submit(event)}>
        <VStack alignItems="stretch" gap="3">
          <styled.label htmlFor={id}>{m.storage_refoundStorage()}</styled.label>
          <Input
            id={id}
            value={storage}
            disabled={busy}
            onChange={(event) => setStorage(event.target.value)}
          />
          <label>
            <input
              type="checkbox"
              checked={confirmed}
              disabled={busy}
              onChange={(event) => setConfirmed(event.target.checked)}
            />{" "}
            {m.storage_refoundConfirm()}
          </label>
          <Button type="submit" loading={busy} disabled={!confirmed}>
            {m.storage_refound()}
          </Button>
        </VStack>
      </styled.form>
    </Section>
  );
}

function RefoundDone({ result }: { result: RefoundResult }) {
  return (
    <VStack role="status" alignItems="stretch" gap="1" my="2">
      <Text>
        {m.storage_refoundDone({ storage: result.storage, carried: String(result.carried) })}
      </Text>
      {result.left > 0 && (
        <Text fontSize="sm">{m.storage_refoundLeft({ left: String(result.left) })}</Text>
      )}
      {result.ghcr_package && <Text fontSize="sm">{m.storage_refoundGhcr()}</Text>}
    </VStack>
  );
}

/** Says the member history is nearly full. */
export function NearLimitAlert({ text }: { text: string }) {
  return (
    <Alert.Root role="note" borderRadius="md" borderWidth="1px" py={3} px={4} my="3">
      <Alert.Indicator aria-hidden="true" />
      <Alert.Content fontSize="sm">{text}</Alert.Content>
    </Alert.Root>
  );
}
