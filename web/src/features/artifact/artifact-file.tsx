import { useState } from "react";
import { Box, Flex, VStack } from "styled-system/jsx";
import { ConfirmDeleteDialog } from "../../components/confirm-delete-dialog";
import { Button, Input, Text } from "../../components/ui";
import type { ArtifactRow } from "../../lib/types";
import { m } from "../../paraglide/messages";
import { EditDotenv } from "./dotenv-editor";
import { CandidateReview } from "./candidate-review";
import { fileActions } from "./file-row";
import type { ArtifactsView } from "./use-artifacts";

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

/** One file of the workspace: its state, and what can be done with it. */
export function ArtifactFile({
  row,
  duplicates,
  view,
}: {
  row: ArtifactRow;
  duplicates: ReadonlySet<string>;
  view: ArtifactsView;
}) {
  const actions = fileActions(row, duplicates);
  // Removing or reviewing waits until the outbox is published.
  const blocked = view.busy || view.data?.outbox !== 0;
  return (
    <Flex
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
      {actions.editDotenv && <EditDotenv row={row} view={view} disabled={blocked} />}
      {actions.removable && (
        <RemoveTracked
          row={row}
          published={actions.published}
          disabled={blocked}
          remove={view.remove}
        />
      )}
      {actions.pull === "choosePath" && <Checkout row={row} busy={view.busy} pull={view.pull} />}
      {actions.pull === "direct" && (
        <Button
          variant="outline"
          disabled={view.busy}
          onClick={() => void view.pull(row.id, row.path)}
        >
          {m.artifact_pull()}
        </Button>
      )}
      {actions.review && (
        <CandidateReview
          key={JSON.stringify(row.candidates.map((candidate) => candidate.commit))}
          row={row}
          busy={blocked}
          resolve={view.resolveCandidate}
        />
      )}
    </Flex>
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
  published,
  disabled,
  remove,
}: {
  row: ArtifactRow;
  published: boolean;
  disabled: boolean;
  remove: (row: ArtifactRow) => Promise<unknown>;
}) {
  const [open, setOpen] = useState(false);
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
