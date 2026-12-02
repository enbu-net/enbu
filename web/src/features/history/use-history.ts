import { useState } from "react";
import { toDisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type { Diff, EnvironmentTarget, ExposedValue, HistoryEntry } from "../../lib/types";
import { firstError, useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";

/**
 * The revisions of one environment, comparing two of them and restoring one
 * (`enbu history list|diff|restore`). A restore refused because the screen is
 * out of date reads the workspace and the history again before failing.
 */
export function useHistory(
  repoPath: string,
  target: EnvironmentTarget,
  refresh: () => Promise<void>,
) {
  const env = target.environment;
  const history = useQuery(env, () => backend.ListHistory(env));
  const [diff, setDiff] = useState<Diff | null>(null);
  const [restored, setRestored] = useState<number | null>(null);
  const action = useAction();
  return {
    entries: history.data ?? null,
    diff,
    restored,
    dismissRestored: () => setRestored(null),
    busy: action.busy,
    ...firstError(action, history),
    compare: (from: number, to: number) =>
      action.run(async () => setDiff(await backend.DiffHistory(env, from, to))),
    restore: (entry: HistoryEntry) =>
      action.run(async () => {
        try {
          await backend.RestoreHistory(repoPath, target, entry.tag);
        } catch (err) {
          if (toDisplayError(err).code === "conflict")
            await Promise.all([refresh(), history.reload()]);
          throw err;
        }
        setRestored(entry.index);
        setDiff(null);
        await Promise.all([history.reload(), refresh()]);
      }),
  };
}

/** The values a device that lost access could read, worked out on request (`enbu history exposed`). */
export function useExposedValues(env: string) {
  const [values, setValues] = useState<ExposedValue[] | null>(null);
  const action = useAction();
  return {
    ...action,
    values,
    check: () => action.run(async () => setValues(await backend.ExposedValues(env))),
  };
}
