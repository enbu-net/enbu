import { useCallback, useEffect, useId, useRef, useState } from "react";
import { FilePlus, Trash2, Upload, X } from "lucide-react";
import { Box, Flex, HStack, styled } from "styled-system/jsx";
import { Button, Heading, Input, Text } from "../../components/ui";
import { ConfirmDeleteDialog } from "../../components/confirm-delete-dialog";
import { ModalDialog } from "../../components/modal-dialog";
import { Notice } from "../../components/notice";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type { EnvironmentTarget, FilesStatus, PushResult } from "../../lib/types";
import type { RunTransfer } from "../dashboard/use-transfer";
import { m } from "../../paraglide/messages";

/** What each state of a file means, and what the person can do about it. */
export function fileStateLabel(state: string): string {
  switch (state) {
    case "synced":
      return m.files_stateSynced();
    case "changed":
      return m.files_stateChanged();
    case "outdated":
      return m.files_stateOutdated();
    case "diverged":
      return m.files_stateDiverged();
    case "new":
      return m.files_stateNew();
    case "missing":
      return m.files_stateMissing();
    case "untracked":
      return m.files_stateUntracked();
    case "removed":
      return m.files_stateRemoved();
    default:
      return state;
  }
}

/** The files a push sends: those changed in the folder. */
export function changedFiles(status: FilesStatus | null): string[] {
  return (status?.files ?? [])
    .filter((file) => file.state === "changed" || file.state === "diverged")
    .map((file) => file.path);
}

/** Standard base64 of bytes, which AddFile takes. */
export function toBase64(bytes: Uint8Array): string {
  let binary = "";
  for (let i = 0; i < bytes.length; i += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return btoa(binary);
}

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
  const env = target.environment;
  const [status, setStatus] = useState<FilesStatus | null>(null);
  const [pushing, setPushing] = useState(false);
  const [pushed, setPushed] = useState<PushResult | null>(null);
  const [conflict, setConflict] = useState<string[] | null>(null);
  const [removing, setRemoving] = useState<string | null>(null);
  const [removeLoading, setRemoveLoading] = useState(false);
  const [chosen, setChosen] = useState<{ path: string; content: string } | null>(null);
  const [addLoading, setAddLoading] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const addTrigger = useRef<HTMLButtonElement>(null);
  // Only the latest read may show: switching environments starts a new one.
  const request = useRef(0);

  const load = useCallback(async () => {
    const id = ++request.current;
    try {
      const next = await backend.FileStatus(env);
      if (id === request.current) setStatus(next);
    } catch (err) {
      if (id !== request.current) return;
      // A conflict or an unreachable storage shows elsewhere on the screen.
      setStatus(null);
      const display = toDisplayError(err);
      if (display.code !== "secret_conflict") onError(display);
    }
  }, [env, onError]);

  useEffect(() => {
    void load();
  }, [load, reloadKey]);

  async function push(paths: string[], force: boolean) {
    setPushing(true);
    try {
      await transfer("push", async () => {
        setPushed(await backend.PushFiles(repoPath, target, paths, force));
      });
      setConflict(null);
      await onChanged();
    } catch (err) {
      const display = toDisplayError(err);
      if (display.code === "file_conflict" && !force) {
        setConflict((display.params.paths ?? "").split(", ").filter(Boolean));
      }
      onError(display);
    } finally {
      setPushing(false);
      await load();
    }
  }

  async function add(path: string, content: string) {
    setAddLoading(true);
    try {
      await transfer("add", async () => {
        await backend.AddFile(repoPath, target, path, content);
      });
      setChosen(null);
      await onChanged();
    } catch (err) {
      onError(toDisplayError(err));
    } finally {
      setAddLoading(false);
      await load();
    }
  }

  const changed = changedFiles(status);
  const files = status?.files ?? [];
  return (
    <Box mt="8" data-testid="file-list">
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
          <input
            ref={input}
            type="file"
            hidden
            data-testid="add-file-input"
            onChange={(event) => {
              const file = event.target.files?.[0];
              event.target.value = "";
              if (!file) return;
              file.arrayBuffer().then(
                (buffer) =>
                  setChosen({ path: file.name, content: toBase64(new Uint8Array(buffer)) }),
                (err: unknown) => onError(toDisplayError(err)),
              );
            }}
          />
          <Button
            ref={addTrigger}
            size="sm"
            variant="outline"
            disabled={!env}
            title={m.files_addDescription()}
            onClick={() => input.current?.click()}
          >
            <FilePlus size={14} />
            {m.files_add()}
          </Button>
          <Button
            size="sm"
            colorPalette="accent"
            disabled={changed.length === 0}
            loading={pushing}
            title={m.files_pushDescription()}
            onClick={() => void push(changed, false)}
          >
            <Upload size={14} />
            {m.files_push({ count: changed.length })}
          </Button>
        </HStack>
      </Flex>
      {pushed && (
        <Notice onDismiss={() => setPushed(null)}>
          <Text fontSize="sm">{m.files_pushed({ paths: pushed.pushed.join(", ") || "-" })}</Text>
          {pushed.merged.length > 0 && (
            <Text fontSize="sm">{m.files_merged({ paths: pushed.merged.join(", ") })}</Text>
          )}
        </Notice>
      )}
      {conflict && conflict.length > 0 && (
        <Notice onDismiss={() => setConflict(null)}>
          <Text fontSize="sm">{m.files_conflict({ paths: conflict.join(", ") })}</Text>
          <Button
            size="sm"
            variant="outline"
            loading={pushing}
            onClick={() => void push(conflict, true)}
          >
            {m.files_keepMine()}
          </Button>
        </Notice>
      )}
      <Box overflow="hidden" borderWidth="1px" borderColor="border.default" borderRadius="xl">
        <styled.ul listStyle="none" m="0" p="0">
          {files.map((file) => (
            <styled.li
              key={file.path}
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
              {file.state !== "removed" && (
                <Button
                  size="sm"
                  variant="ghost"
                  aria-label={m.files_removeLabel({ path: file.path })}
                  onClick={() => setRemoving(file.path)}
                >
                  <Trash2 size={14} aria-hidden="true" />
                </Button>
              )}
            </styled.li>
          ))}
        </styled.ul>
        {files.length === 0 && (
          <Text color="fg.muted" textAlign="center" py="6">
            {m.files_empty()}
          </Text>
        )}
      </Box>
      <ConfirmDeleteDialog
        open={removing !== null}
        title={m.files_removeTitle({ path: removing ?? "" })}
        description={m.files_removeDescription()}
        cancelLabel={m.config_cancel()}
        confirmLabel={m.files_remove()}
        loading={removeLoading}
        onClose={() => setRemoving(null)}
        onConfirm={async () => {
          if (!removing) return;
          setRemoveLoading(true);
          try {
            await backend.RemoveFiles(repoPath, target, [removing]);
            setRemoving(null);
            await onChanged();
          } catch (err) {
            onError(toDisplayError(err));
          } finally {
            setRemoveLoading(false);
            await load();
          }
        }}
      />
      {chosen && (
        <FilePathModal
          initial={chosen.path}
          loading={addLoading}
          triggerRef={addTrigger}
          onClose={() => setChosen(null)}
          onAdd={(path) => add(path, chosen.content)}
        />
      )}
    </Box>
  );
}

/** Asks where the team's pulls save a chosen file. */
function FilePathModal({
  initial,
  loading,
  triggerRef,
  onClose,
  onAdd,
}: {
  initial: string;
  loading: boolean;
  triggerRef: React.RefObject<HTMLElement | null>;
  onClose: () => void;
  onAdd: (path: string) => void | Promise<void>;
}) {
  const [path, setPath] = useState(initial);
  const titleId = useId();
  const inputId = useId();
  const helpId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  return (
    <ModalDialog
      labelledBy={titleId}
      dismissible={!loading}
      initialFocusRef={inputRef}
      returnFocusRef={triggerRef}
      onClose={onClose}
    >
      <Flex justify="space-between" align="start" gap="4" mb="5">
        <Heading id={titleId} size="lg" fontWeight="extrabold">
          {m.files_addTitle()}
        </Heading>
        <Button
          type="button"
          variant="ghost"
          w="32px"
          h="32px"
          p="0"
          aria-label={m.config_cancel()}
          disabled={loading}
          onClick={onClose}
        >
          <X size={16} aria-hidden="true" />
        </Button>
      </Flex>
      {/* A form, so Enter submits natively, which an IME's confirming Enter does not. */}
      <styled.form
        onSubmit={(event) => {
          event.preventDefault();
          if (path.trim() && !loading) void onAdd(path.trim());
        }}
      >
        <styled.label htmlFor={inputId} display="block" mb="2" fontSize="sm" fontWeight="semibold">
          {m.files_addPath()}
        </styled.label>
        <Input
          ref={inputRef}
          id={inputId}
          value={path}
          spellCheck={false}
          autoComplete="off"
          aria-describedby={helpId}
          disabled={loading}
          onChange={(event) => setPath(event.target.value)}
        />
        <Text id={helpId} fontSize="sm" color="fg.muted" mt="2">
          {m.files_addPathHelp()}
        </Text>
        <HStack justify="end" gap="2" mt="5">
          <Button type="button" variant="ghost" disabled={loading} onClick={onClose}>
            {m.config_cancel()}
          </Button>
          <Button type="submit" colorPalette="accent" loading={loading} disabled={!path.trim()}>
            {m.files_addConfirm()}
          </Button>
        </HStack>
      </styled.form>
    </ModalDialog>
  );
}
