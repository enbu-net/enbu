import { useState } from "react";
import { toDisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type { EnvInfo, MemberInfo } from "../../lib/types";
import { firstError, useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";
import { environmentResource, levelChanges, levelOf, type Level } from "./access-level";

/**
 * Who can see one environment, and changing it. Every change reads the
 * workspace (onChanged) and the members again.
 */
export function useEnvironmentAccess(environment: EnvInfo, onChanged: () => Promise<void>) {
  const query = useQuery("members", () => backend.ListMembers());
  const action = useAction();
  const resource = environmentResource(environment);
  const change = (call: () => Promise<void>) =>
    action.run(async () => {
      await call();
      await onChanged();
      await query.reload();
    });
  return {
    members: query.data ?? [],
    resource,
    busy: action.busy,
    ...firstError(action, query),
    restrict: (restricted: boolean) =>
      change(() => backend.RestrictEnvironment(environment.name, restricted)),
    setLevel: async (member: MemberInfo, level: Level) => {
      const steps = levelChanges(levelOf(member, resource), level);
      if (steps.length === 0) return;
      await change(async () => {
        for (const { role, on } of steps) {
          // One Control change after another: changes sent at once would fork it.
          // oxlint-disable-next-line no-await-in-loop -- see above
          await backend.SetRole(member.device_id, role, environment.name, on);
        }
      });
    },
  };
}

/** What the last deletion left behind: the name it had and its stored revisions. */
export type KeptRevisions = { name: string; incarnation: string };

/**
 * Renaming and deleting environments and deleting stored revisions (`enbu
 * switch --move|--delete [--purge]|--purge-incarnation`). Each change reads
 * the workspace again.
 */
export function useEnvironmentChanges(refresh: () => Promise<void>) {
  const action = useAction();
  const [kept, setKept] = useState<KeptRevisions | null>(null);
  const [purged, setPurged] = useState<number | null>(null);
  return {
    ...action,
    kept,
    purged,
    dismissKept: () => setKept(null),
    dismissPurged: () => setPurged(null),
    /** Resolves whether the revisions were deleted. */
    purgeIncarnation: async (incarnation: string) =>
      (await action.run(async () => {
        setPurged(await backend.PurgeIncarnation(incarnation));
        setKept(null);
      })) === null,
    rename: (from: string, to: string) =>
      action.run(async () => {
        if (to === from) return;
        await backend.RenameEnvironment(from, to);
        await refresh();
      }),
    remove: (name: string, purge: boolean) =>
      action.run(async () => {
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
        await refresh();
      }),
  };
}
