import { useRef, useState, type RefObject } from "react";
import { FileMinus, FilePlus, Upload } from "lucide-react";
import { Box, Flex, HStack, styled } from "styled-system/jsx";
import { Button, Heading, Text } from "../../components/ui";
import { ConfirmDeleteDialog } from "../../components/confirm-delete-dialog";
import { List } from "../../components/list";
import { Notice } from "../../components/notice";
import { WarningList } from "../../components/warning-list";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import {
  FileCondition,
  type EnvironmentTarget,
  type FileState,
  type PushResult,
  type SetAsideRevision,
} from "../../lib/types";
import type { RunTransfer } from "../dashboard/use-transfer";
import { m } from "../../paraglide/messages";
import { getLocale } from "../../paraglide/runtime";
import { FilePathModal } from "./file-path-modal";
import { changedFiles, fileStateLabel, toBase64 } from "./file-state";
import { useFiles } from "./use-files";

/**
 * The environment's files and how the folder compares with them: a file
 * chosen here is added, the files changed in the folder are sent with one
 * button, and a file can stop being shared. reloadKey changes when something
 * else (a pull) may have changed the folder.
 */
export function FilesPanel({
  repoPath,
  target,
  reloadKey,
  transfer,
  onChanged,
  onError,
}: {
  repoPath: string;
  target: EnvironmentTarget;
  reloadKey: string;
  transfer: RunTransfer;
  /** Called after the environment changed, so the variables are read again. */
  onChanged: () => Promise<void>;
  onError: (error: DisplayError) => void;
}) {
  const files = useFiles({ repoPath, target, reloadKey, transfer, onChanged, onError });
  const [removing, setRemoving] = useState<string | null>(null);
  const [chosen, setChosen] = useState<{ path: string; content: string } | null>(null);
  const [setAsideSeen, setSetAsideSeen] = useState(false);
  const addTrigger = useRef<HTMLButtonElement>(null);
  const changed = changedFiles(files.status);
  const list = files.status?.files ?? [];
  return (
    <Box mb="8" data-testid="file-list">
      <Flex justify="space-between" align="center" gap="3" mb="3" flexWrap="wrap">
        <Box>
          <Heading as="h3" size="md" fontWeight="bold">
            {m.files_title()}
          </Heading>
          <Text fontSize="sm" color="fg.muted">
            {m.files_description()}
          </Text>
        </Box>
        <HStack gap="2">
          <AddFileButton
            buttonRef={addTrigger}
            disabled={!target.environment}
            onChosen={setChosen}
            onError={(err) => onError(toDisplayError(err))}
          />
          <Button
            size="sm"
            colorPalette="accent"
            disabled={changed.length === 0}
            loading={files.pushing}
            title={m.files_pushDescription()}
            onClick={() => void files.push(changed, false)}
          >
            <Upload size={14} />
            {m.files_push({ count: changed.length })}
          </Button>
        </HStack>
      </Flex>
      {files.pushed && <PushedNotice result={files.pushed} onDismiss={files.dismissPushed} />}
      {!setAsideSeen && files.status && files.status.set_aside.length > 0 && (
        <SetAsideNotice
          revisions={files.status.set_aside}
          onDismiss={() => setSetAsideSeen(true)}
        />
      )}
      {files.conflict && files.conflict.length > 0 && (
        <Notice onDismiss={files.dismissConflict}>
          <Text fontSize="sm">{m.files_conflict({ paths: files.conflict.join(", ") })}</Text>
          <Button
            size="sm"
            variant="outline"
            loading={files.pushing}
            onClick={() => void files.push(files.conflict ?? [], true)}
          >
            {m.files_keepMine()}
          </Button>
        </Notice>
      )}
      <List>
        <styled.ul listStyle="none" m="0" p="0">
          {list.map((file) => (
            <FileRow key={file.path} file={file} onRemove={() => setRemoving(file.path)} />
          ))}
        </styled.ul>
        {list.length === 0 && (
          <Text color="fg.muted" textAlign="center" py="6">
            {m.files_empty()}
          </Text>
        )}
      </List>
      <ConfirmDeleteDialog
        open={removing !== null}
        title={m.files_removeTitle({ path: removing ?? "" })}
        description={m.files_removeDescription()}
        cancelLabel={m.config_cancel()}
        confirmLabel={m.files_remove()}
        loading={files.removing}
        onClose={() => setRemoving(null)}
        onConfirm={async () => {
          if (removing && (await files.remove(removing))) setRemoving(null);
        }}
      />
      {chosen && (
        <FilePathModal
          initial={chosen.path}
          loading={files.adding}
          triggerRef={addTrigger}
          onClose={() => setChosen(null)}
          onAdd={async (path) => {
            if (await files.add(path, chosen.content)) setChosen(null);
          }}
        />
      )}
    </Box>
  );
}

/** Picks a file from the device and reads it, for the path dialog to add. */
function AddFileButton({
  buttonRef,
  disabled,
  onChosen,
  onError,
}: {
  buttonRef: RefObject<HTMLButtonElement | null>;
  disabled: boolean;
  onChosen: (file: { path: string; content: string }) => void;
  onError: (err: unknown) => void;
}) {
  const input = useRef<HTMLInputElement>(null);
  return (
    <>
      <input
        ref={input}
        type="file"
        hidden
        data-testid="add-file-input"
        onChange={(event) => {
          const file = event.target.files?.[0];
          event.target.value = "";
          if (!file) return;
          file
            .arrayBuffer()
            .then(
              (buffer) => onChosen({ path: file.name, content: toBase64(new Uint8Array(buffer)) }),
              onError,
            );
        }}
      />
      <Button
        ref={buttonRef}
        size="sm"
        variant="outline"
        disabled={disabled}
        title={m.files_addDescription()}
        onClick={() => input.current?.click()}
      >
        <FilePlus size={14} />
        {m.files_add()}
      </Button>
    </>
  );
}

/** Changes a Control change set aside without vouching for them (app.SetAsideRevision). */
function SetAsideNotice({
  revisions,
  onDismiss,
}: {
  revisions: SetAsideRevision[];
  onDismiss: () => void;
}) {
  return (
    <Notice onDismiss={onDismiss}>
      {revisions.map((r) => (
        <Text key={r.revision} fontSize="sm">
          {m.files_setAside({
            author: r.author,
            by: r.by,
            date: new Date(r.timestamp).toLocaleString(getLocale()),
          })}
        </Text>
      ))}
      <Text fontSize="sm">{m.files_setAsideHint()}</Text>
    </Notice>
  );
}

/** What the last push sent, and which of those files it merged. */
function PushedNotice({ result, onDismiss }: { result: PushResult; onDismiss: () => void }) {
  return (
    <Notice onDismiss={onDismiss}>
      <Text fontSize="sm">{m.files_pushed({ paths: result.pushed.join(", ") || "-" })}</Text>
      {result.merged.length > 0 && (
        <Text fontSize="sm">{m.files_merged({ paths: result.merged.join(", ") })}</Text>
      )}
      {result.unmerged.length > 0 && (
        <Text fontSize="sm">{m.files_unmerged({ paths: result.unmerged.join(", ") })}</Text>
      )}
      <WarningList warnings={result.warnings} />
    </Notice>
  );
}

/** One file with its state; a file the environment dropped cannot be removed again. */
function FileRow({ file, onRemove }: { file: FileState; onRemove: () => void }) {
  return (
    <styled.li
      display="flex"
      alignItems="center"
      justifyContent="space-between"
      gap="3"
      px="4"
      py="2"
      borderBottomWidth="1px"
      borderColor="border.default"
      _last={{ borderBottomWidth: "0" }}
    >
      <Box minW="0">
        <Text fontFamily="mono" fontSize="sm" overflowWrap="anywhere">
          {file.path}
        </Text>
        <Text fontSize="xs" color="fg.muted">
          {fileStateLabel(file.state)}
        </Text>
      </Box>
      {file.state !== FileCondition.FileRemoved && (
        <Button
          size="sm"
          variant="ghost"
          aria-label={m.files_removeLabel({ path: file.path })}
          onClick={onRemove}
        >
          <FileMinus size={14} aria-hidden="true" />
        </Button>
      )}
    </styled.li>
  );
}
