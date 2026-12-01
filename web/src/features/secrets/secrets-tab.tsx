import { useRef, useState } from "react";
import { Download } from "lucide-react";
import { HStack } from "styled-system/jsx";
import { Button, Text } from "../../components/ui";
import { ConflictPanel } from "../../components/conflict-panel";
import { SectionHeader } from "../../components/layout";
import { List, LoadingStatus } from "../../components/list";
import { displayError, toDisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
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
  const { currentEnvironment: env, secrets, conflicts, refresh, setError } = workspace;
  const incarnation = workspace.environments.find(({ name }) => env === name)?.incarnation ?? "";
  const repoPath = repo.path ?? "";
  const target: EnvironmentTarget = {
    workspace_id: workspace.workspaceID,
    environment: env,
    incarnation,
  };
  const actions = useSecrets({ repoPath, target, transfer, refresh, setError });
  const addEnvironmentTriggerRef = useRef<HTMLButtonElement>(null);
  const [creatingEnvironment, setCreatingEnvironment] = useState(false);
  const rowKey = (key: string) => JSON.stringify([env, incarnation, key]);
  const list = secrets?.secrets ?? [];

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
                setError(toDisplayError(err));
              }
            }}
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
      {/* Only the first load shows the spinner: a refresh keeps the rows, and
          with them the focused input, mounted. */}
      {workspace.loading && !secrets ? (
        <LoadingStatus />
      ) : !env ? null : conflicts && conflicts.conflicts.length > 0 ? (
        <ConflictPanel
          key={conflicts.heads.join()}
          set={conflicts}
          loading={actions.resolving}
          onResolve={(choices) => actions.resolve(conflicts.heads, choices)}
        />
      ) : (
        <List data-testid="secret-list" data-environment={secrets?.environment}>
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
          key={JSON.stringify([env, incarnation])}
          existingKeys={list.map((secret) => secret.key)}
          onDuplicate={(key) => setError(displayError("secret_already_exists", { key }))}
          onAdd={actions.add}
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
