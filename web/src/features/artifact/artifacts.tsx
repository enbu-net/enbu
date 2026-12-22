import { Box, Flex, VStack } from "styled-system/jsx";
import { CopyField } from "../../components/copy-field";
import { ErrorAlert } from "../../components/error-alert";
import { Button, Heading, Text } from "../../components/ui";
import { m } from "../../paraglide/messages";
import { ApproveDevice, RequestAccess } from "./membership";
import { BranchReview } from "./branch-review";
import { RecoveryReview } from "./recovery-review";
import { collisions } from "./review";
import { useArtifacts, type ArtifactsView } from "./use-artifacts";
import { ArtifactTrackForm } from "./artifact-track-form";
import { ArtifactFile } from "./artifact-file";
import { ArtifactHistory } from "./artifact-history";

export function Artifacts({ path, selection }: { path: string; selection: string }) {
  const view = useArtifacts(path, selection);
  const workspaceKey = JSON.stringify([path, selection]);
  const branches = view.data?.branches;
  const duplicates = collisions(view.data?.files ?? []);
  return (
    <VStack alignItems="stretch" gap="4" p="5" maxW="4xl" mx="auto" aria-busy={view.busy}>
      <Heading as="h1">{m.artifact_title()}</Heading>
      <Text color="fg.muted" overflowWrap="anywhere">
        {path}
      </Text>
      <Flex gap="2" flexWrap="wrap">
        <Button variant="outline" disabled={view.busy} onClick={() => void view.refresh()}>
          {m.artifact_refresh()}
        </Button>
        {!branches && (
          <Button disabled={view.busy || !view.data} onClick={() => void view.push()}>
            {view.data && view.data.outbox > 0
              ? m.artifact_retry({ count: view.data.outbox })
              : m.artifact_push()}
          </Button>
        )}
      </Flex>
      {view.error && <ErrorAlert error={view.error} />}
      {view.data?.historyNearLimit === true && (
        <Text role="status" color="status.danger">
          {m.artifact_historyNearLimit()}
        </Text>
      )}
      <ManagementResume view={view} />
      {view.join && <RequestAccess {...view.join} />}
      <ApproveDevice
        key={workspaceKey}
        available={Boolean(view.data) && !branches}
        busy={view.busy}
        inspect={view.inspectEnrollment}
        admit={view.admit}
      />
      {branches && (
        <BranchReview
          key={JSON.stringify(branches.map((b) => b.head))}
          branches={branches}
          busy={view.busy}
          resolve={view.resolve}
        />
      )}
      <ArtifactTrackForm busy={view.busy} track={view.track} />
      {view.data && !branches && (
        <>
          <Text color="fg.muted" role="status">
            {m.artifact_summary({ count: view.data.files.length, pending: view.data.pending })}
          </Text>
          <ArtifactHistory
            key={workspaceKey}
            path={path}
            selection={selection}
            files={view.data.files}
          />
        </>
      )}
      {view.data?.recovery.map((commit) => (
        <Box key={commit}>
          <Text overflowWrap="anywhere">{commit}</Text>
          <Button disabled={view.busy} onClick={() => void view.previewRecovery(commit)}>
            {m.artifact_reviewRecovery()}
          </Button>
        </Box>
      ))}
      {view.recovery && (
        <RecoveryReview
          preview={view.recovery}
          cancel={view.cancelRecovery}
          recover={view.recover}
        />
      )}
      {view.data?.files.map((row) => (
        <ArtifactFile key={row.id} row={row} duplicates={duplicates} view={view} />
      ))}
    </VStack>
  );
}

function ManagementResume({ view }: { view: ArtifactsView }) {
  const management = view.data?.management;
  if (!management) return null;
  const { control, state } = management;
  const published = state === "published";
  const canResume = published || state === "retryable";
  return (
    <VStack gap="2" alignItems="stretch">
      <Text role="status">
        {published
          ? m.artifact_managementPublished()
          : canResume
            ? m.artifact_managementPending()
            : m.artifact_managementStale()}
      </Text>
      <CopyField label={m.artifact_managementId()} value={control} />
      {canResume && (
        <Button
          variant="outline"
          disabled={view.busy}
          onClick={() => void view.resumeManagement(control)}
        >
          {published ? m.artifact_finishManagement() : m.artifact_retryManagement()}
        </Button>
      )}
    </VStack>
  );
}
