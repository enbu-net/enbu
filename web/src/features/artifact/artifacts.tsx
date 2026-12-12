import { useState } from "react";
import { Box, Flex, VStack } from "styled-system/jsx";
import { ConfirmDeleteDialog } from "../../components/confirm-delete-dialog";
import { ErrorAlert } from "../../components/error-alert";
import { Button, Heading, Input, Text } from "../../components/ui";
import { m } from "../../paraglide/messages";
import { ApproveDevice, RequestAccess } from "./membership";
import { CandidateReview } from "./candidate-review";
import { BranchReview } from "./branch-review";
import { RecoveryReview } from "./recovery-review";
import { collisions } from "./review";
import type { ArtifactRow } from "../../lib/types";
import { useArtifacts } from "./use-artifacts";

function stateLabel(state: string) {
  switch (state) {
    case "added":
      return m.artifact_added();
    case "changed":
      return m.artifact_changed();
    case "unchanged":
      return m.artifact_unchanged();
    case "unavailable":
      return m.artifact_unavailable();
    default:
      return m.artifact_remote();
  }
}

export function Artifacts({ path, selection }: { path: string; selection: string }) {
  const view = useArtifacts(path, selection);
  const [file, setFile] = useState("");
  const branches = view.data?.branches;
  const duplicate = collisions(view.data?.files ?? []);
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
      {!view.data && !view.busy && <RequestAccess request={view.request} enroll={view.enroll} />}
      {view.data && !branches && <ApproveDevice busy={view.busy} admit={view.admit} />}
      {branches && (
        <BranchReview
          key={JSON.stringify(branches.map((b) => b.head))}
          branches={branches}
          busy={view.busy}
          resolve={view.resolve}
        />
      )}
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (!file || view.busy) return;
          void view.track(file).then((error) => {
            if (!error) setFile("");
            return error;
          });
        }}
      >
        <Flex gap="2">
          <Input
            aria-label={m.artifact_path()}
            placeholder={m.artifact_path()}
            value={file}
            disabled={view.busy}
            onChange={(event) => setFile(event.target.value)}
          />
          <Button type="submit" disabled={view.busy || !file}>
            {m.artifact_add()}
          </Button>
        </Flex>
      </form>
      {view.data && !branches && (
        <Text color="fg.muted" role="status">
          {m.artifact_summary({ count: view.data.files.length, pending: view.data.pending })}
        </Text>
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
        <Flex
          key={row.id}
          data-artifact={row.id}
          gap="3"
          alignItems="center"
          justifyContent="space-between"
          flexWrap="wrap"
        >
          <Box minW="0" overflowWrap="anywhere">
            <Text>{row.path || row.id}</Text>
            <Text color="fg.muted">
              {stateLabel(row.state)} {m.artifact_versions({ count: row.versions })}
            </Text>
          </Box>
          {row.state !== "remote" && (
            <RemoveTracked
              row={row}
              disabled={view.busy || view.data?.outbox !== 0}
              remove={view.remove}
            />
          )}
          {row.versions > 0 &&
            (row.state === "remote" && (!row.path || duplicate.has(row.path.toLowerCase())) ? (
              <Checkout row={row} busy={view.busy} pull={view.pull} />
            ) : (
              <Button
                variant="outline"
                disabled={view.busy}
                onClick={() => void view.pull(row.id, row.path)}
              >
                {m.artifact_pull()}
              </Button>
            ))}
          {row.candidates.length > 1 && (
            <CandidateReview
              key={JSON.stringify(row.candidates.map((candidate) => candidate.commit))}
              row={row}
              busy={view.busy || view.data?.outbox !== 0}
              resolve={view.resolveCandidate}
            />
          )}
        </Flex>
      ))}
    </VStack>
  );
}

function Checkout({
  row,
  busy,
  pull,
}: {
  row: ArtifactRow;
  busy: boolean;
  pull: (id: string, path: string) => Promise<unknown>;
}) {
  const [path, setPath] = useState("");
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        if (!busy && path) void pull(row.id, path);
      }}
    >
      <VStack alignItems="stretch" gap="2">
        <Text fontSize="xs" overflowWrap="anywhere">
          {row.id}
        </Text>
        <Input
          aria-label={m.artifact_destination({ id: row.id })}
          placeholder={m.artifact_path()}
          value={path}
          onChange={(event) => setPath(event.target.value)}
          disabled={busy}
        />
        <Button type="submit" variant="outline" disabled={busy || !path}>
          {m.artifact_pull()}
        </Button>
      </VStack>
    </form>
  );
}

function RemoveTracked({
  row,
  disabled,
  remove,
}: {
  row: ArtifactRow;
  disabled: boolean;
  remove: (row: ArtifactRow) => Promise<unknown>;
}) {
  const [open, setOpen] = useState(false);
  const published = (row.base?.length ?? 0) > 0;
  const label = published ? m.artifact_stopSharing() : m.artifact_untrack();
  return (
    <>
      <Button variant="outline" disabled={disabled} onClick={() => setOpen(true)}>
        {label}
      </Button>
      <ConfirmDeleteDialog
        open={open}
        title={published ? m.artifact_stopTitle() : m.artifact_untrackTitle()}
        description={published ? m.artifact_stopHelp() : m.artifact_untrackHelp()}
        cancelLabel={m.artifact_cancel()}
        confirmLabel={label}
        loading={disabled}
        onClose={() => setOpen(false)}
        onConfirm={async () => {
          await remove(row);
          setOpen(false);
        }}
      >
        <Text mt="3" fontWeight="semibold" overflowWrap="anywhere">
          {row.path}
        </Text>
      </ConfirmDeleteDialog>
    </>
  );
}
