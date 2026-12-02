import { useState } from "react";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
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
  transfer,
  refresh,
  setError,
}: {
  repoPath: string;
  target: EnvironmentTarget;
  transfer: RunTransfer;
  refresh: () => Promise<void>;
  setError: (error: DisplayError | null) => void;
}) {
  const env = target.environment;
  const [pulling, setPulling] = useState(false);
  const [resolving, setResolving] = useState(false);
  // A pull's notice belongs to the environment it pulled: its buttons pull
  // again, so it is hidden once another environment is shown.
  const noticeKey = JSON.stringify([repoPath, target]);
  const [pulled, setPulled] = useState<{ key: string; result: WrittenFile } | null>(null);
  // Counts pulls, which may change the folder, so the file list compares again.
  const [pulls, setPulls] = useState(0);

  async function change(action: () => Promise<void>): Promise<boolean> {
    try {
      await action();
      return true;
    } catch (err) {
      const display = toDisplayError(err);
      if (display.code === "conflict") await refresh();
      setError(display);
      return false;
    }
  }

  // A file at a path this computer has not saved before waits until the
  // person agrees to it, so a member cannot quietly place files here, and a
  // file changed here is replaced only when the person asks.
  async function pull(confirm: string[] = [], replaceFiles: string[] = []) {
    setPulling(true);
    try {
      await transfer(Operation.OpPull, async () => {
        const result = await backend.PullFiles(env, false, confirm, replaceFiles);
        setPulled(notablePull(result) ? { key: noticeKey, result } : null);
        await refresh();
      });
    } catch (err) {
      setError(toDisplayError(err));
    } finally {
      setPulling(false);
      setPulls((n) => n + 1);
    }
  }

  async function resolve(heads: string[], choices: ConflictChoice[]) {
    setResolving(true);
    let failure: DisplayError | null = null;
    try {
      await backend.ResolveConflicts(env, heads, choices);
    } catch (err) {
      failure = toDisplayError(err);
    } finally {
      setResolving(false);
    }
    // If someone wrote meanwhile, this shows the values they added.
    await refresh();
    if (failure) setError(failure);
  }

  return {
    pulling,
    pullNotice: pulled?.key === noticeKey ? pulled.result : null,
    dismissPull: () => setPulled(null),
    pulls,
    pull,
    resolving,
    resolve,
    switchTo: (environment: string) =>
      change(async () => {
        if (environment === env) return;
        await backend.SwitchEnvironment(environment);
        await refresh();
      }),
    edit: (key: string, value: string) =>
      change(async () => {
        await backend.EditSecret(repoPath, target, key, value);
        await refresh();
      }),
    remove: (key: string) =>
      change(() =>
        transfer(Operation.OpDelete, async () => {
          await backend.DeleteSecret(repoPath, target, key);
          await refresh();
        }),
      ),
    add: (key: string, value: string) =>
      change(() =>
        transfer(Operation.OpAdd, async () => {
          await backend.AddSecret(repoPath, target, key, value);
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
