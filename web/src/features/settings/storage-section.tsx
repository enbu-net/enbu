import { VStack } from "styled-system/jsx";
import { CopyField } from "../../components/copy-field";
import { ErrorAlert } from "../../components/error-alert";
import { Text } from "../../components/ui";
import { useSession } from "../../lib/session";
import { m } from "../../paraglide/messages";
import { Section } from "./section";
import { useDeviceIdentity } from "./use-settings-backend";

export function StorageSection() {
  const { repo } = useSession();
  const identity = useDeviceIdentity();
  if (!repo?.artifact) return null;
  return (
    <Section title={m.storage_title()}>
      <VStack alignItems="stretch" gap="2" overflowWrap="anywhere">
        <Text>{repo.storage}</Text>
        {identity.error && <ErrorAlert error={identity.error} />}
        {identity.data && !identity.loading && !identity.error && (
          <>
            <Text>{m.artifact_device()}</Text>
            <CopyField label={m.artifact_device()} value={identity.data.device_id} />
            <Text>
              {identity.data.backend} · {identity.data.algorithm}
            </Text>
          </>
        )}
      </VStack>
    </Section>
  );
}
