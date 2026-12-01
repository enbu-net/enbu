import { useRef, useState } from "react";
import { Box } from "styled-system/jsx";
import { Button, Text } from "../../components/ui";
import { ConfirmDeleteDialog } from "../../components/confirm-delete-dialog";
import { ErrorAlert } from "../../components/error-alert";
import { Notice } from "../../components/notice";
import { SectionHeader } from "../../components/layout";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type { EnvInfo } from "../../lib/types";
import type { Workspace } from "../dashboard/use-workspace";
import { EnvironmentNameModal } from "../secrets/environment-selector";
import { AccessDialog } from "./access-dialog";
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
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<DisplayError | null>(null);
  // What the last deletion left behind, and what a purge deleted.
  const [kept, setKept] = useState<{ name: string; incarnation: string } | null>(null);
  const [purged, setPurged] = useState<number | null>(null);
  const triggerRef = useRef<HTMLElement | null>(null);
  const accessEnvironment = workspace.environments.find((e) => e.name === access);

  /** Runs action and shows its failure; resolves whether it succeeded. */
  async function run(action: () => Promise<void>): Promise<boolean> {
    setBusy(true);
    setError(null);
    try {
      await action();
      return true;
    } catch (err) {
      setError(toDisplayError(err));
      return false;
    } finally {
      setBusy(false);
    }
  }

  function purgeIncarnation(incarnation: string) {
    return run(async () => {
      setPurged(await backend.PurgeIncarnation(incarnation));
      setKept(null);
    });
  }

  return (
    <>
      <SectionHeader title={m.dashboard_environments()} />
      {error && (
        <Box mb="4">
          <ErrorAlert error={error} onDismiss={() => setError(null)} />
        </Box>
      )}
      {kept && (
        <Notice onDismiss={() => setKept(null)}>
          <Text fontSize="sm">{m.environments_kept({ name: kept.name })}</Text>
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
        <Notice onDismiss={() => setPurged(null)}>
          <Text fontSize="sm">{m.environments_purged({ count: String(purged) })}</Text>
        </Notice>
      )}
      <Box overflow="hidden" borderWidth="1px" borderColor="border.default" borderRadius="xl">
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
      </Box>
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
          const from = renaming?.name ?? "";
          const to = newName.trim();
          await run(async () => {
            if (to !== from) {
              await backend.RenameEnvironment(from, to);
              await workspace.refresh();
            }
          });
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
          const name = deleting?.name ?? "";
          await run(async () => {
            const result = await backend.DeleteEnvironment(name, purge).catch((err: unknown) => {
              // The environment is gone from the list, so offer to finish the
              // purge here instead of asking for its incarnation.
              const shown = toDisplayError(err);
              if (shown.code === "purge_incomplete" && shown.params.incarnation) {
                setKept({ name, incarnation: shown.params.incarnation });
              }
              throw err;
            });
            setKept(result.incarnation ? { name, incarnation: result.incarnation } : null);
            setPurged(purge ? result.purged : null);
            await workspace.refresh();
          });
          setDeleting(null);
        }}
      >
        <PurgeCheckbox checked={purge} disabled={busy} onChange={setPurge} />
      </ConfirmDeleteDialog>
    </>
  );
}
