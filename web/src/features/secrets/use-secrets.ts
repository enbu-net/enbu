import { useState } from "react";
import type { DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import {
  Operation,
  type EnvironmentTarget,
  type ConflictChoice,
  type WrittenFile,
} from "../../lib/types";
import { useAction } from "../../lib/use-action";
import type { RunTransfer } from "../dashboard/use-transfer";

/** Whether a pull did something the person should see: wrote, held back or removed a file. */
export function notablePull(result: WrittenFile): boolean {
  const { written, pending, blocked, removed } = result.files;
  return written.length + pending.length + blocked.length + removed.length > 0;
}

/**
 * The operations of the secrets screen on the environment it shows. Every
 * change names that environment (target), so a save from the screen cannot
 * land in another one selected or re-created meanwhile; a change refused
 * because the screen is out of date reloads it before showing the failure.
 */
export function useSecrets({
  repoPath,
  target,
  path,
  transfer,
  refresh,
  setError,
}: {
  repoPath: string;
  target: EnvironmentTarget;
  /** The key-value file whose variables the screen changes. */
  path: string;
  transfer: RunTransfer;
  refresh: () => Promise<void>;
  setError: (error: DisplayError | null) => void;
}) {
  const env = target.environment;
  const pulling = useAction();
  const resolving = useAction();
  const changing = useAction();
  // A pull's notice belongs to the environment it pulled: its buttons pull
  // again, so it is hidden once another environment is shown.
  const noticeKey = JSON.stringify([repoPath, target]);
  const [pulled, setPulled] = useState<{ key: string; result: WrittenFile } | null>(null);
  // Counts pulls, which may change the folder, so the file list compares again.
  const [pulls, setPulls] = useState(0);

  async function change(action: () => Promise<void>): Promise<boolean> {
    const failed = await changing.run(action);
    if (failed) {
      if (failed.code === "conflict") await refresh();
      setError(failed);
    }
    return failed === null;
  }

  // A file at a path this computer has not saved before waits until the
  // person agrees to it, so a member cannot quietly place files here, and a
  // file changed here is replaced only when the person asks.
  async function pull(confirm: string[] = [], replaceFiles: string[] = []) {
    const failed = await pulling.run(() =>
      transfer(Operation.OpPull, async () => {
        const result = await backend.PullFiles(env, false, confirm, replaceFiles);
        setPulled(notablePull(result) ? { key: noticeKey, result } : null);
        await refresh();
      }),
    );
    setPulls((n) => n + 1);
    if (failed) setError(failed);
  }

  async function resolve(heads: string[], choices: ConflictChoice[]) {
    const failed = await resolving.run(() => backend.ResolveConflicts(env, heads, choices));
    // If someone wrote meanwhile, this shows the values they added.
    await refresh();
    if (failed) setError(failed);
  }

  return {
    pulling: pulling.busy,
    pullNotice: pulled?.key === noticeKey ? pulled.result : null,
    dismissPull: () => setPulled(null),
    pulls,
    pull,
    resolving: resolving.busy,
    resolve,
    switchTo: (environment: string) =>
      change(async () => {
        if (environment === env) return;
        await backend.SwitchEnvironment(environment);
        await refresh();
      }),
    edit: (key: string, value: string) =>
      change(async () => {
        await backend.EditVariable(repoPath, target, path, key, value);
        await refresh();
      }),
    remove: (key: string) =>
      change(() =>
        transfer(Operation.OpDelete, async () => {
          await backend.DeleteVariable(repoPath, target, path, key);
          await refresh();
        }),
      ),
    add: (key: string, value: string) =>
      change(() =>
        transfer(Operation.OpAdd, async () => {
          await backend.AddVariable(repoPath, target, path, key, value);
          await refresh();
        }),
      ),
  };
}

/** Creates an environment and switches to it; resolves to the failure, or null. */
export function useCreateEnvironment(refresh: () => Promise<void>) {
  const { busy, run } = useAction();
  return {
    busy,
    create: (name: string) =>
      run(async () => {
        await backend.CreateEnvironment(name);
        await backend.SwitchEnvironment(name);
        await refresh();
      }),
  };
}
