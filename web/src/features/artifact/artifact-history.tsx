import { useId, useState } from "react";
import { Flex, VStack, styled } from "styled-system/jsx";
import { ErrorAlert } from "../../components/error-alert";
import { ModalDialog } from "../../components/modal-dialog";
import { Button, Heading, Input, Text } from "../../components/ui";
import type { ArtifactRow } from "../../lib/types";
import { m } from "../../paraglide/messages";
import { useArtifactHistory } from "./use-artifact-history";
import { collisions } from "./review";

type Selection = { path: string; selection: string };

export function ArtifactHistory({
  path,
  selection,
  files,
}: Selection & {
  files: readonly ArtifactRow[];
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="outline" onClick={() => setOpen(true)}>
        {m.artifact_historyTitle()}
      </Button>
      {open && (
        <HistoryDialog
          key={JSON.stringify([path, selection])}
          path={path}
          selection={selection}
          files={files}
          close={() => setOpen(false)}
        />
      )}
    </>
  );
}

function HistoryDialog({
  path,
  selection,
  files,
  close,
}: Selection & {
  files: readonly ArtifactRow[];
  close: () => void;
}) {
  const label = useId();
  const help = useId();
  const picker = useId();
  const field = useId();
  const [input, setInput] = useState("");
  const [selected, setSelected] = useState("");
  function update(id: string) {
    setInput(id);
    setSelected("");
  }
  const choices = files.filter((file) => file.versions > 0);
  const duplicates = collisions(choices);
  return (
    <ModalDialog labelledBy={label} describedBy={help} wide onClose={close}>
      <VStack gap="3" alignItems="stretch">
        <Heading id={label} as="h2" size="md">
          {m.artifact_historyTitle()}
        </Heading>
        <Text id={help} color="fg.muted">
          {m.artifact_historyHelp()}
        </Text>
        <form
          onSubmit={(event) => {
            event.preventDefault();
            setSelected(input.trim());
          }}
        >
          <VStack gap="2" alignItems="stretch">
            {choices.length > 0 && (
              <>
                <styled.label htmlFor={picker}>{m.artifact_historySharedFile()}</styled.label>
                <styled.select
                  id={picker}
                  value={choices.some((file) => file.id === input) ? input : ""}
                  onChange={(event) => update(event.target.value)}
                  color="fg.default"
                  bg="bg.surface"
                  borderWidth="1px"
                  borderColor="border.default"
                  borderRadius="md"
                  minW="0"
                >
                  <option value="">{m.artifact_historyPickFile()}</option>
                  {choices.map((file) => (
                    <option key={file.id} value={file.id}>
                      {file.path && duplicates.has(file.path.toLowerCase())
                        ? m.artifact_historyDuplicateFile({ path: file.path, id: file.id })
                        : file.path || file.id}
                    </option>
                  ))}
                </styled.select>
              </>
            )}
            <styled.label htmlFor={field}>{m.artifact_historyId()}</styled.label>
            <Input id={field} value={input} onChange={(event) => update(event.target.value)} />
            <Button type="submit" disabled={input.trim() === ""}>
              {m.artifact_historyShow()}
            </Button>
          </VStack>
        </form>
        {selected && (
          <HistoryResults key={selected} path={path} selection={selection} id={selected} />
        )}
        <Flex justifyContent="end">
          <Button variant="outline" onClick={close}>
            {m.common_close()}
          </Button>
        </Flex>
      </VStack>
    </ModalDialog>
  );
}

const pageSize = 50;

function HistoryResults({ path, selection, id }: Selection & { id: string }) {
  const [visible, setVisible] = useState(pageSize);
  const history = useArtifactHistory(path, selection, id);
  if (history.loading) return <Text role="status">{m.artifact_historyLoading()}</Text>;
  if (history.error)
    return (
      <VStack gap="2" alignItems="stretch">
        <ErrorAlert error={history.error} />
        <Button variant="outline" onClick={() => void history.reload()}>
          {m.artifact_historyRetry()}
        </Button>
      </VStack>
    );
  const data = history.data;
  if (!data) return null;
  return (
    <VStack gap="2" alignItems="stretch">
      {data.pending > 0 && (
        <>
          <Text role="status">{m.artifact_historyPending({ count: data.pending })}</Text>
          <Button variant="outline" onClick={() => void history.reload()}>
            {m.artifact_historyRefresh()}
          </Button>
        </>
      )}
      {data.versions.length === 0 ? (
        <Text role="status">{m.artifact_historyEmpty()}</Text>
      ) : (
        <styled.ol display="grid" gap="2" aria-label={m.artifact_historyTitle()} role="list">
          {data.versions.slice(0, visible).map((row) => (
            <styled.li
              key={row.commit}
              borderWidth="1px"
              borderColor="border.default"
              borderRadius="md"
              p="2"
              overflowWrap="anywhere"
            >
              <Text fontWeight="semibold">{versionLabel(row.deleted, row.current)}</Text>
              {row.name && <Text>{row.name}</Text>}
              <Text fontFamily="mono" fontSize="xs" color="fg.muted">
                {row.commit}
              </Text>
            </styled.li>
          ))}
        </styled.ol>
      )}
      {visible < data.versions.length && (
        <Button variant="outline" onClick={() => setVisible((count) => count + pageSize)}>
          {m.artifact_historyMore({ count: data.versions.length - visible })}
        </Button>
      )}
    </VStack>
  );
}

function versionLabel(deleted: boolean, current: boolean) {
  if (deleted) return current ? m.artifact_historyCurrentDeletion() : m.artifact_historyDeletion();
  return current ? m.artifact_historyLive() : m.artifact_historyEarlier();
}
