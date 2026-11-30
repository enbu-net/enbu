import { useId, useRef, useState } from "react";
import { Download, Plus } from "lucide-react";
import { Box, HStack, styled } from "styled-system/jsx";
import { Button, Input, Spinner, Text } from "../../components/ui";
import { ConfirmDeleteDialog } from "../../components/confirm-delete-dialog";
import { ConflictPanel } from "../../components/conflict-panel";
import { Notice } from "../../components/notice";
import { SectionHeader } from "../../components/layout";
import { displayError, toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type { EnvironmentTarget, ImportResult, RepoInfo, WrittenFile } from "../../lib/types";
import type { RunTransfer } from "../dashboard/use-transfer";
import type { Workspace } from "../dashboard/use-workspace";
import { EnvironmentNameModal, EnvironmentSelector } from "./environment-selector";
import { ImportButton } from "./import-button";
import { SecretRow } from "./secret-row";
import { m } from "../../paraglide/messages";

export function SecretsTab({
  repo,
  workspace,
  transfer,
}: {
  repo: RepoInfo;
  workspace: Workspace;
  transfer: RunTransfer;
}) {
  const { currentEnvironment: env, secrets, conflicts, refresh, setError } = workspace;
  const incarnation = workspace.environments.find(({ name }) => env === name)?.incarnation ?? "";
  // Every change names the repository and environment this screen shows, so a
  // save from it cannot land in another one selected or re-created meanwhile.
  const repoPath = repo.path ?? "";
  const target: EnvironmentTarget = {
    workspace_id: workspace.workspaceID,
    environment: env,
    incarnation,
  };
  const [pullLoading, setPullLoading] = useState(false);
  // A pull's notice belongs to the environment it pulled: its buttons pull
  // again, so it is hidden once another environment is shown.
  const noticeKey = `${repoPath}\n${target.workspace_id}\n${env}\n${incarnation}`;
  const [pulled, setPulled] = useState<{ key: string; result: WrittenFile } | null>(null);
  const pullNotice = pulled?.key === noticeKey ? pulled.result : null;
  const setPullNotice = (result: WrittenFile | null) =>
    setPulled(result ? { key: noticeKey, result } : null);
  const [imported, setImported] = useState<ImportResult | null>(null);
  const [replaceFile, setReplaceFile] = useState<string | null>(null);
  const [resolveLoading, setResolveLoading] = useState(false);
  const addEnvironmentTriggerRef = useRef<HTMLButtonElement>(null);
  const [environmentModalOpen, setEnvironmentModalOpen] = useState(false);
  const [newEnv, setNewEnv] = useState("");
  const [environmentCreateLoading, setEnvironmentCreateLoading] = useState(false);

  const report = (err: unknown) => setError(toDisplayError(err));
  // A conflict may mean the screen is out of date: show what is there now.
  async function reportChange(err: unknown) {
    const display = toDisplayError(err);
    if (display.code === "conflict") await refresh();
    setError(display);
  }

  // A pull refuses to overwrite an output file it cannot read; the person
  // confirms, and the pull runs again replacing the file.
  // A file at a path this computer has not saved before waits until the
  // person agrees to it, so a member cannot quietly place files here.
  async function pull(replace: boolean, confirm: string[] = [], replaceFiles: string[] = []) {
    setPullLoading(true);
    try {
      await transfer("pull", async () => {
        const result = await backend.PullSecrets(env, replace, confirm, replaceFiles);
        const files = result.files;
        const notable =
          result.kept.length > 0 ||
          result.removed.length > 0 ||
          files.written.length > 0 ||
          files.pending.length > 0 ||
          files.blocked.length > 0 ||
          files.removed.length > 0;
        setPullNotice(notable ? result : null);
        await refresh();
      });
      setReplaceFile(null);
    } catch (err) {
      const display = toDisplayError(err);
      if (display.code === "output_unreadable" && !replace) {
        setReplaceFile(display.params.file ?? "");
      } else {
        setReplaceFile(null);
        setError(display);
      }
    } finally {
      setPullLoading(false);
    }
  }

  async function createEnvironment() {
    const created = newEnv.trim();
    if (!created) return;
    setEnvironmentCreateLoading(true);
    setError(null);
    try {
      await backend.CreateEnvironment(created);
      await backend.SwitchEnvironment(created);
      await refresh();
      setEnvironmentModalOpen(false);
      setNewEnv("");
    } catch (err) {
      report(err);
    } finally {
      setEnvironmentCreateLoading(false);
    }
  }

  return (
    <>
      <SectionHeader
        title={
          <EnvironmentSelector
            environments={workspace.environments}
            value={env}
            addTriggerRef={addEnvironmentTriggerRef}
            onSelect={async (environment) => {
              if (environment === env) return;
              try {
                await backend.SwitchEnvironment(environment);
                await refresh();
              } catch (err) {
                report(err);
              }
            }}
            onAdd={() => setEnvironmentModalOpen(true)}
          />
        }
      >
        <HStack gap="2">
          <ImportButton
            repoPath={repoPath}
            target={target}
            onError={setError}
            onImported={async (result) => {
              setImported(result);
              await refresh();
            }}
          />
          <Button
            size="sm"
            variant="outline"
            loading={pullLoading}
            disabled={!env}
            title={m.dashboard_pullDescription()}
            onClick={() => void pull(false)}
          >
            <Download size={14} />
            {m.dashboard_pull()}
          </Button>
        </HStack>
      </SectionHeader>
      {pullNotice && (
        <PullNotice
          result={pullNotice}
          loading={pullLoading}
          onSave={(paths) => void pull(false, paths)}
          onReplace={() => void pull(false, [], pullNotice.files.blocked)}
          onDismiss={() => setPullNotice(null)}
        />
      )}
      {imported && (
        <Notice onDismiss={() => setImported(null)}>
          {m.import_done({
            environment: imported.environment,
            added: imported.added.length,
            updated: imported.updated.length,
            unchanged: imported.unchanged.length,
          })}
        </Notice>
      )}
      <ConfirmDeleteDialog
        open={replaceFile !== null}
        title={m.dashboard_pullReplaceTitle({ file: replaceFile ?? "" })}
        description={m.dashboard_pullReplaceDescription()}
        cancelLabel={m.config_cancel()}
        confirmLabel={m.dashboard_pullReplace()}
        loading={pullLoading}
        onClose={() => setReplaceFile(null)}
        onConfirm={() => pull(true)}
      />
      {/* Only the first load shows the spinner: a refresh keeps the rows, and
          with them the focused input, mounted. */}
      {workspace.loading && !secrets ? (
        <HStack role="status" py="8" justify="center">
          <Spinner size="sm" aria-hidden="true" />
          <Text color="fg.muted">{m.common_loading()}</Text>
        </HStack>
      ) : !env ? null : conflicts && conflicts.conflicts.length > 0 ? (
        <ConflictPanel
          key={conflicts.heads.join()}
          set={conflicts}
          loading={resolveLoading}
          onResolve={async (choices) => {
            setResolveLoading(true);
            let failure: DisplayError | null = null;
            try {
              await backend.ResolveConflicts(env, conflicts.heads, choices);
            } catch (err) {
              failure = toDisplayError(err);
            } finally {
              setResolveLoading(false);
            }
            // If someone wrote meanwhile, this shows the values they added.
            await refresh();
            if (failure) setError(failure);
          }}
        />
      ) : (
        <Box
          data-testid="secret-list"
          data-environment={secrets?.environment}
          overflow="hidden"
          borderWidth="1px"
          borderColor="border.default"
          borderRadius="xl"
        >
          {secrets?.secrets.map((secret) => (
            <SecretRow
              key={JSON.stringify([env, incarnation, secret.key])}
              secretKey={secret.key}
              secretValue={secret.value}
              onEdit={async (value) => {
                try {
                  await backend.EditSecret(repoPath, target, secret.key, value);
                  await refresh();
                } catch (err) {
                  await reportChange(err);
                }
              }}
              onDelete={async () => {
                try {
                  await transfer("delete", async () => {
                    await backend.DeleteSecret(repoPath, target, secret.key);
                    await refresh();
                  });
                } catch (err) {
                  await reportChange(err);
                }
              }}
              deleteLabel={m.dashboard_delete()}
            />
          ))}
          {(secrets?.secrets.length ?? 0) === 0 && (
            <Text color="fg.muted" textAlign="center" py="8">
              {m.dashboard_empty()}
            </Text>
          )}
        </Box>
      )}
      {env && (
        <AddSecretForm
          key={JSON.stringify([env, incarnation])}
          existingKeys={secrets?.secrets.map((secret) => secret.key) ?? []}
          onDuplicate={(key) => setError(displayError("secret_already_exists", { key }))}
          onAdd={async (key, value) => {
            try {
              await transfer("add", async () => {
                await backend.AddSecret(repoPath, target, key, value);
                await refresh();
              });
              return true;
            } catch (err) {
              await reportChange(err);
              return false;
            }
          }}
        />
      )}
      <EnvironmentNameModal
        open={environmentModalOpen}
        value={newEnv}
        loading={environmentCreateLoading}
        triggerRef={addEnvironmentTriggerRef}
        onValueChange={setNewEnv}
        onClose={() => {
          if (environmentCreateLoading) return;
          setEnvironmentModalOpen(false);
          setNewEnv("");
        }}
        onCreate={createEnvironment}
      />
    </>
  );
}

function PullNotice({
  result,
  loading,
  onSave,
  onReplace,
  onDismiss,
}: {
  result: WrittenFile;
  loading: boolean;
  /** Pulls again, saving the files at these new paths. */
  onSave: (paths: string[]) => void;
  /** Pulls again, replacing the files enbu did not write that were in the way. */
  onReplace: () => void;
  onDismiss: () => void;
}) {
  const files = result.files;
  return (
    <Notice onDismiss={onDismiss}>
      {result.removed.length > 0 && (
        <Text fontSize="sm">{m.dashboard_pullRemoved({ keys: result.removed.join(", ") })}</Text>
      )}
      {result.kept.length > 0 && (
        <Text fontSize="sm">{m.dashboard_pullKept({ keys: result.kept.join(", ") })}</Text>
      )}
      {files.written.length > 0 && (
        <Text fontSize="sm">
          {m.dashboard_pullFilesWritten({ paths: files.written.join(", ") })}
        </Text>
      )}
      {files.removed.length > 0 && (
        <Text fontSize="sm">
          {m.dashboard_pullFilesRemoved({ paths: files.removed.join(", ") })}
        </Text>
      )}
      {files.pending.length > 0 && (
        <>
          <Text fontSize="sm">
            {m.dashboard_pullFilesPending({ paths: files.pending.join(", ") })}
          </Text>
          <Button
            size="sm"
            variant="outline"
            loading={loading}
            onClick={() => onSave(files.pending)}
          >
            {m.dashboard_pullFilesSave()}
          </Button>
        </>
      )}
      {files.blocked.length > 0 && (
        <>
          <Text fontSize="sm">
            {m.dashboard_pullFilesBlocked({ paths: files.blocked.join(", ") })}
          </Text>
          <Button size="sm" variant="outline" loading={loading} onClick={onReplace}>
            {m.dashboard_pullFilesReplace()}
          </Button>
        </>
      )}
    </Notice>
  );
}

/** Adds a secret; Enter in either field submits. */
function AddSecretForm({
  existingKeys,
  onDuplicate,
  onAdd,
}: {
  existingKeys: string[];
  onDuplicate: (key: string) => void;
  /** Resolves true when the secret was added, so the form clears. */
  onAdd: (key: string, value: string) => Promise<boolean>;
}) {
  const [key, setKey] = useState("");
  const [value, setValue] = useState("");
  const [loading, setLoading] = useState(false);
  const keyId = useId();
  const valueId = useId();

  async function submit() {
    const trimmedKey = key.trim();
    if (!trimmedKey || loading) return;
    if (existingKeys.includes(trimmedKey)) {
      onDuplicate(trimmedKey);
      return;
    }
    setLoading(true);
    try {
      if (await onAdd(trimmedKey, value)) {
        setKey("");
        setValue("");
      }
    } finally {
      setLoading(false);
    }
  }

  return (
    <styled.form
      mt="4"
      p="3"
      display="grid"
      gridTemplateColumns={{
        base: "1fr",
        lg: "minmax(160px,.8fr) minmax(220px,1.2fr) auto",
      }}
      gap="2"
      alignItems="end"
      bg="bg.muted"
      borderRadius="lg"
      onSubmit={(event) => {
        event.preventDefault();
        void submit();
      }}
    >
      <Box>
        <styled.label htmlFor={keyId} display="block" mb="1" fontSize="xs" fontWeight="semibold">
          {m.dashboard_key()}
        </styled.label>
        <Input
          id={keyId}
          name="key"
          autoComplete="off"
          spellCheck={false}
          value={key}
          onChange={(event) => setKey(event.target.value)}
        />
      </Box>
      <Box>
        <styled.label htmlFor={valueId} display="block" mb="1" fontSize="xs" fontWeight="semibold">
          {m.dashboard_value()}
        </styled.label>
        <Input
          id={valueId}
          name="value"
          autoComplete="off"
          spellCheck={false}
          value={value}
          onChange={(event) => setValue(event.target.value)}
        />
      </Box>
      <Button type="submit" colorPalette="accent" loading={loading} disabled={!key.trim()}>
        <Plus size={15} />
        {m.dashboard_add()}
      </Button>
    </styled.form>
  );
}
