import { useState } from "react";
import { listParam, toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { Operation, type EnvironmentTarget, type PushResult } from "../../lib/types";
import { useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";
import type { RunTransfer } from "../dashboard/use-transfer";

/**
 * The files of one environment and the operations on them: read the status,
 * push what changed (keeping mine on a conflict), add a file, stop sharing
 * one. Every operation reads the status again when it ends, whatever
 * happened, and a failure goes to onError.
 */
export function useFiles({
  repoPath,
  target,
  reloadKey,
  transfer,
  onChanged,
  onError,
}: {
  repoPath: string;
  target: EnvironmentTarget;
  /** Changes when something else (a pull) may have changed the folder. */
  reloadKey: string;
  transfer: RunTransfer;
  onChanged: () => Promise<void>;
  onError: (error: DisplayError) => void;
}) {
  const env = target.environment;
  const pushing = useAction();
  const adding = useAction();
  const removing = useAction();
  const [pushed, setPushed] = useState<PushResult | null>(null);
  const [conflict, setConflict] = useState<string[] | null>(null);
  // A failed read shows no list; a conflict or an unreachable storage shows
  // elsewhere on the screen.
  const { data: status = null, reload: load } = useQuery(
    JSON.stringify([env, reloadKey]),
    async () => {
      try {
        return await backend.FileStatus(env);
      } catch (err) {
        const display = toDisplayError(err);
        if (display.code !== "edit_conflict") onError(display);
        return null;
      }
    },
  );

  /** Runs one operation through its own action; resolves whether it worked. */
  async function operate(
    operation: ReturnType<typeof useAction>,
    action: () => Promise<void>,
    onFailure?: (error: DisplayError) => void,
  ): Promise<boolean> {
    const failed = await operation.run(async () => {
      await action();
      await onChanged();
    });
    if (failed) {
      onFailure?.(failed);
      onError(failed);
    }
    await load();
    return failed === null;
  }

  const push = (paths: string[], force: boolean) =>
    operate(
      pushing,
      async () => {
        await transfer(Operation.OpPush, async () => {
          setPushed(await backend.PushFiles(repoPath, target, paths, force));
        });
        setConflict(null);
      },
      (display) => {
        if (display.code === "file_conflict" && !force) {
          setConflict(listParam(display, "paths"));
        }
      },
    );

  const add = (path: string, content: string) =>
    operate(adding, () =>
      transfer(Operation.OpAdd, () => backend.AddFile(repoPath, target, path, content)),
    );

  const remove = (path: string) =>
    operate(removing, () => backend.RemoveFiles(repoPath, target, [path]));

  return {
    status,
    pushed,
    conflict,
    pushing: pushing.busy,
    adding: adding.busy,
    removing: removing.busy,
    dismissPushed: () => setPushed(null),
    dismissConflict: () => setConflict(null),
    push,
    add,
    remove,
  };
}
