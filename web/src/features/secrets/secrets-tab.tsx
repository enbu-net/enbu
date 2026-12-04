import { useRef, useState } from "react";
import { Download } from "lucide-react";
import { Flex, HStack, styled } from "styled-system/jsx";
import { Button, Text } from "../../components/ui";
import { NativeSelect } from "../../components/ui/native-select";
import { ConflictPanel } from "../../components/conflict-panel";
import { SectionHeader } from "../../components/layout";
import { List, LoadingStatus } from "../../components/list";
import { displayError } from "../../lib/app-error";
import type { EnvironmentTarget, RepoInfo } from "../../lib/types";
import type { RunTransfer } from "../dashboard/use-transfer";
import type { Workspace } from "../dashboard/use-workspace";
import { FilesPanel } from "../files/files-panel";
import { m } from "../../paraglide/messages";
import { CreateEnvironmentModal } from "./create-environment-modal";
import { EnvironmentSelector } from "./environment-selector";
import { AddSecretForm, PullNotice } from "./secret-notices";
import { SecretRow } from "./secret-row";
import { useSecrets } from "./use-secrets";
import { shownVariableFile, variableFileChoices, variablesOf } from "./variable-files";

/** The variables and files of the environment chosen at the top, with pulling and adding. */
export function SecretsTab({
  repo,
  workspace,
  transfer,
}: {
  repo: RepoInfo;
  workspace: Workspace;
  transfer: RunTransfer;
}) {
  const { currentEnvironment: env, variables, conflicts, refresh, setError } = workspace;
  const incarnation = workspace.environments.find(({ name }) => env === name)?.incarnation ?? "";
  const repoPath = repo.path ?? "";
  const target: EnvironmentTarget = {
    workspace_id: workspace.workspaceID,
    environment: env,
    incarnation,
  };
  // Any file of the environment that reads as KEY=VALUE lines can be edited
  // here; the picked one stays while the environment still has it.
  const [pickedFile, setPickedFile] = useState("");
  const path = shownVariableFile(pickedFile, variables);
  const fileChoices = variableFileChoices(variables);
  const actions = useSecrets({ repoPath, target, path, transfer, refresh, setError });
  const addEnvironmentTriggerRef = useRef<HTMLButtonElement>(null);
  const [creatingEnvironment, setCreatingEnvironment] = useState(false);
  const rowKey = (key: string) => JSON.stringify([env, incarnation, path, key]);
  const list = variablesOf(variables, path);

  return (
    <>
      <SectionHeader
        title={
          <EnvironmentSelector
            environments={workspace.environments}
            value={env}
            addTriggerRef={addEnvironmentTriggerRef}
            onSelect={(environment) => void actions.switchTo(environment)}
            onAdd={() => setCreatingEnvironment(true)}
          />
        }
      >
        <HStack gap="2">
          <Button
            size="sm"
            variant="outline"
            loading={actions.pulling}
            disabled={!env}
            title={m.dashboard_pullDescription()}
            onClick={() => void actions.pull()}
          >
            <Download size={14} />
            {m.dashboard_pull()}
          </Button>
        </HStack>
      </SectionHeader>
      {actions.pullNotice && (
        <PullNotice
          result={actions.pullNotice}
          loading={actions.pulling}
          onSave={(paths) => void actions.pull(paths)}
          onReplace={() => void actions.pull([], actions.pullNotice?.files.blocked)}
          onDismiss={actions.dismissPull}
        />
      )}
      {env && (
        <FilesPanel
          key={JSON.stringify([repoPath, target.workspace_id, env, incarnation])}
          repoPath={repoPath}
          target={target}
          reloadKey={`${actions.pulls}\n${list.map((secret) => `${secret.key}=${secret.value}`).join("\n")}`}
          transfer={transfer}
          onChanged={refresh}
          onError={setError}
        />
      )}
      {env && (
        <Text fontSize="sm" color="fg.muted" mb="2">
          {m.dashboard_variablesSavedNote()}
        </Text>
      )}
      {env && fileChoices.length > 1 && (
        <Flex alignItems="center" gap="2" mb="2">
          <styled.label htmlFor="variable-file-select" fontSize="sm" color="fg.muted">
            {m.dashboard_variableFile()}
          </styled.label>
          <NativeSelect
            id="variable-file-select"
            value={path}
            onChange={(event) => setPickedFile(event.target.value)}
          >
            {fileChoices.map((choice) => (
              <option key={choice} value={choice}>
                {choice}
              </option>
            ))}
          </NativeSelect>
        </Flex>
      )}
      {/* Only the first load shows the spinner: a refresh keeps the rows, and
          with them the focused input, mounted. */}
      {workspace.loading && !variables ? (
        <LoadingStatus />
      ) : !env ? null : conflicts && conflicts.conflicts.length > 0 ? (
        <ConflictPanel
          key={conflicts.heads.join()}
          set={conflicts}
          loading={actions.resolving}
          onResolve={(choices) => actions.resolve(conflicts.heads, choices)}
        />
      ) : (
        <List data-testid="secret-list" data-environment={variables?.environment} data-file={path}>
          {list.map((secret) => (
            <SecretRow
              key={rowKey(secret.key)}
              secretKey={secret.key}
              secretValue={secret.value}
              onEdit={async (value) => {
                await actions.edit(secret.key, value);
              }}
              onDelete={async () => {
                await actions.remove(secret.key);
              }}
              deleteLabel={m.dashboard_delete()}
            />
          ))}
          {list.length === 0 && (
            <Text color="fg.muted" textAlign="center" py="8">
              {m.dashboard_empty()}
            </Text>
          )}
        </List>
      )}
      {env && (
        <AddSecretForm
          key={JSON.stringify([env, incarnation, path])}
          existingKeys={list.map((secret) => secret.key)}
          onDuplicate={(key) => setError(displayError("variable_already_exists", { key }))}
          onAdd={actions.add}
        />
      )}
      <CreateEnvironmentModal
        open={creatingEnvironment}
        triggerRef={addEnvironmentTriggerRef}
        refresh={refresh}
        onClose={() => setCreatingEnvironment(false)}
        onError={setError}
      />
    </>
  );
}
