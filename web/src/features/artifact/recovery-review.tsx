import { useId } from "react";
import { Flex, VStack } from "styled-system/jsx";
import { ModalDialog } from "../../components/modal-dialog";
import { Button, Heading, Text } from "../../components/ui";
import type { ArtifactRecoveryPreview } from "../../lib/types";
import { m } from "../../paraglide/messages";

export function RecoveryReview({
  preview,
  cancel,
  recover,
}: {
  preview: ArtifactRecoveryPreview;
  cancel: () => void;
  recover: (commit: string) => Promise<unknown>;
}) {
  const title = useId();
  const blocked =
    preview.changes.length === 0 || preview.changes.some((change) => change.missingBase);
  return (
    <ModalDialog labelledBy={title} onClose={cancel} wide>
      <VStack gap="3" alignItems="stretch" overflowWrap="anywhere">
        <Heading id={title} size="lg">
          {m.artifact_reviewRecovery()}
        </Heading>
        <Text fontSize="xs" fontFamily="mono">
          {preview.commit}
        </Text>
        <Text>{m.artifact_recoveryHelp({ count: preview.changes.length })}</Text>
        {preview.changes.map((change) => (
          <VStack key={change.id} alignItems="stretch" gap="1" p="3" borderWidth="1px" rounded="md">
            {change.name && <Text fontWeight="semibold">{change.name}</Text>}
            {change.path && <Text>{m.artifact_recoveryPath({ path: change.path })}</Text>}
            <Text fontSize="xs" fontFamily="mono">
              {change.id}
            </Text>
            <Text>
              {change.deleted
                ? m.artifact_candidateDeleted()
                : m.artifact_candidateFile({ size: change.size })}
            </Text>
            {change.conflict && <Text fontWeight="semibold">{m.artifact_recoveryConflict()}</Text>}
            {change.missingBase && (
              <Text color="status.danger">{m.artifact_recoveryMissing()}</Text>
            )}
          </VStack>
        ))}
        <Flex gap="2" flexWrap="wrap" justify="end">
          <Button variant="ghost" onClick={cancel}>
            {m.artifact_cancel()}
          </Button>
          <Button disabled={blocked} onClick={() => void recover(preview.commit)}>
            {m.artifact_recover()}
          </Button>
        </Flex>
      </VStack>
    </ModalDialog>
  );
}
