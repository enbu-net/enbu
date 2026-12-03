import { useRef, useState } from "react";
import { Box } from "styled-system/jsx";
import { Button, Text } from "../../components/ui";
import { ConfirmDeleteDialog } from "../../components/confirm-delete-dialog";
import { ErrorAlert } from "../../components/error-alert";
import { Notice } from "../../components/notice";
import { SectionHeader } from "../../components/layout";
import type { EnvInfo } from "../../lib/types";
import type { Workspace } from "../dashboard/use-workspace";
import { EnvironmentNameModal } from "../secrets/environment-selector";
import { AccessDialog } from "./access-dialog";
import { useEnvironmentChanges } from "./use-environments";
import { List } from "../../components/list";
import { m } from "../../paraglide/messages";
import { EnvironmentRow, PurgeCheckbox, PurgeEarlier } from "./environment-row";

/**
 * Renames and deletes environments, deletes stored revisions, and chooses who
 * can see each one, as `enbu switch --move`, `--delete [--purge]`,
 * `--purge-incarnation` and `--restrict` do.
 */
export function EnvironmentsTab({ workspace }: { workspace: Workspace }) {
  const [renaming, setRenaming] = useState<EnvInfo | null>(null);
  const [newName, setNewName] = useState("");
  const [deleting, setDeleting] = useState<EnvInfo | null>(null);
  const [access, setAccess] = useState<string | null>(null);
  const [purge, setPurge] = useState(false);
  const changes = useEnvironmentChanges(workspace.refresh);
  const { busy, error, setError, kept, purged, purgeIncarnation } = changes;
  const triggerRef = useRef<HTMLElement | null>(null);
  const accessEnvironment = workspace.environments.find((e) => e.name === access);

  return (
    <>
      <SectionHeader title={m.dashboard_environments()} />
      {error && (
        <Box mb="4">
          <ErrorAlert error={error} onDismiss={() => setError(null)} />
        </Box>
      )}
      {kept && (
        <Notice onDismiss={changes.dismissKept}>
          <Text fontSize="sm">
            {m.environments_kept({ name: kept.name, id: kept.incarnation })}
          </Text>
          <Button
            size="sm"
            variant="outline"
            loading={busy}
            onClick={() => void purgeIncarnation(kept.incarnation)}
          >
            {m.environments_purgeKept()}
          </Button>
        </Notice>
      )}
      {purged !== null && (
        <Notice onDismiss={changes.dismissPurged}>
          <Text fontSize="sm">{m.environments_purged({ count: String(purged) })}</Text>
        </Notice>
      )}
      <List>
        {workspace.environments.map((environment) => (
          <EnvironmentRow
            key={environment.name}
            environment={environment}
            onAccess={(trigger) => {
              triggerRef.current = trigger;
              setAccess(environment.name);
            }}
            onRename={(trigger) => {
              triggerRef.current = trigger;
              setNewName(environment.name);
              setRenaming(environment);
            }}
            onDelete={(trigger) => {
              triggerRef.current = trigger;
              setPurge(false);
              setDeleting(environment);
            }}
          />
        ))}
      </List>
      {workspace.hiddenEnvironments > 0 && (
        <Text mt="2" fontSize="sm" color="fg.muted" data-testid="hidden-environments">
          {m.environments_hidden({ count: String(workspace.hiddenEnvironments) })}
        </Text>
      )}
      <PurgeEarlier busy={busy} onPurge={purgeIncarnation} />
      {accessEnvironment && (
        <AccessDialog
          environment={accessEnvironment}
          triggerRef={triggerRef}
          onChanged={workspace.refresh}
          onClose={() => setAccess(null)}
        />
      )}
      <EnvironmentNameModal
        open={renaming !== null}
        title={m.environments_renameTitle({ name: renaming?.name ?? "" })}
        confirmLabel={m.environments_rename()}
        value={newName}
        loading={busy}
        triggerRef={triggerRef}
        onValueChange={setNewName}
        onClose={() => setRenaming(null)}
        onCreate={async () => {
          await changes.rename(renaming?.name ?? "", newName.trim());
          setRenaming(null);
        }}
      />
      <ConfirmDeleteDialog
        open={deleting !== null}
        title={m.environments_deleteTitle({ name: deleting?.name ?? "" })}
        description={m.environments_deleteDescription()}
        cancelLabel={m.config_cancel()}
        confirmLabel={m.environments_delete()}
        loading={busy}
        triggerRef={triggerRef}
        onClose={() => setDeleting(null)}
        onConfirm={async () => {
          await changes.remove(deleting?.name ?? "", purge);
          setDeleting(null);
        }}
      >
        <PurgeCheckbox checked={purge} disabled={busy} onChange={setPurge} />
      </ConfirmDeleteDialog>
    </>
  );
}
