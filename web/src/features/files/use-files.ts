import { useCallback, useEffect, useRef, useState } from "react";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type { EnvironmentTarget, FilesStatus, PushResult } from "../../lib/types";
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
  const [status, setStatus] = useState<FilesStatus | null>(null);
  const [pushing, setPushing] = useState(false);
  const [pushed, setPushed] = useState<PushResult | null>(null);
  const [conflict, setConflict] = useState<string[] | null>(null);
  const [adding, setAdding] = useState(false);
  const [removing, setRemoving] = useState(false);
  // Only the latest read may show: switching environments starts a new one.
  const request = useRef(0);

  const load = useCallback(async () => {
    const id = ++request.current;
    try {
      const next = await backend.FileStatus(env);
      if (id === request.current) setStatus(next);
    } catch (err) {
      if (id !== request.current) return;
      // A conflict or an unreachable storage shows elsewhere on the screen.
      setStatus(null);
      const display = toDisplayError(err);
      if (display.code !== "secret_conflict") onError(display);
    }
  }, [env, onError]);

  useEffect(() => {
    void load();
  }, [load, reloadKey]);

  /** Runs one operation with its own busy flag; resolves whether it worked. */
  async function operate(
    setBusy: (busy: boolean) => void,
    action: () => Promise<void>,
    onFailure?: (error: DisplayError) => void,
  ): Promise<boolean> {
    setBusy(true);
    try {
      await action();
      await onChanged();
      return true;
    } catch (err) {
      const display = toDisplayError(err);
      onFailure?.(display);
      onError(display);
      return false;
    } finally {
      setBusy(false);
      await load();
    }
  }

  const push = (paths: string[], force: boolean) =>
    operate(
      setPushing,
      async () => {
        await transfer("push", async () => {
          setPushed(await backend.PushFiles(repoPath, target, paths, force));
        });
        setConflict(null);
      },
      (display) => {
        if (display.code === "file_conflict" && !force) {
          setConflict((display.params.paths ?? "").split(", ").filter(Boolean));
        }
      },
    );

  const add = (path: string, content: string) =>
    operate(setAdding, () =>
      transfer("add", () => backend.AddFile(repoPath, target, path, content)),
    );

  const remove = (path: string) =>
    operate(setRemoving, () => backend.RemoveFiles(repoPath, target, [path]));

  return {
    status,
    pushed,
    conflict,
    pushing,
    adding,
    removing,
    dismissPushed: () => setPushed(null),
    dismissConflict: () => setConflict(null),
    push,
    add,
    remove,
  };
}
