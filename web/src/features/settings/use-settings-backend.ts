import { useState } from "react";
import { backend } from "../../lib/backend";
import { useSession } from "../../lib/session";
import type { RefoundResult, UpdateStatus } from "../../lib/types";
import { useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";

/** The app's version, or "" when it cannot be read. */
export function useAppVersion(): string {
  return useQuery("app-version", () => backend.GetAppVersion().catch(() => "")).data ?? "";
}

export type UpdatePhase = "idle" | "checking" | "checked" | "installing" | "installed";

/** Checks for, installs and restarts into a newer release; a failed step goes back to where it began. */
export function useUpdater() {
  const [phase, setPhase] = useState<UpdatePhase>("idle");
  const [status, setStatus] = useState<UpdateStatus | null>(null);
  const action = useAction();

  const step = (
    from: UpdatePhase,
    during: UpdatePhase,
    to: UpdatePhase,
    call: () => Promise<UpdateStatus>,
  ) =>
    action.run(async () => {
      setPhase(during);
      try {
        setStatus(await call());
        setPhase(to);
      } catch (err) {
        setPhase(from);
        throw err;
      }
    });

  return {
    phase,
    status,
    error: action.error,
    setError: action.setError,
    check: () => step("idle", "checking", "checked", () => backend.CheckForUpdate()),
    install: () => step("checked", "installing", "installed", () => backend.InstallUpdate()),
    restart: () => action.run(() => backend.RestartApp()),
  };
}

/** Switching to and signing out of the accounts on this device; busy names the account being changed. */
export function useAccountActions() {
  const { reloadAll } = useSession();
  const [busy, setBusy] = useState("");
  const action = useAction();
  async function act(account: string, call: () => Promise<void>) {
    setBusy(account);
    await action.run(call);
    setBusy("");
    await reloadAll();
  }
  return {
    busy,
    error: action.error,
    setError: action.setError,
    switchTo: (account: string) => act(account, () => backend.SwitchAccount(account)),
    logout: (account: string) => act(account, () => backend.Logout(account)),
  };
}

/** Moves the workspace's storage (`enbu storage migrate`); resolves whether it moved. */
export function useStorageMigration() {
  const { reloadRepo } = useSession();
  const action = useAction();
  return {
    ...action,
    migrate: async (next: string) => {
      const failure = await action.run(() => backend.ChangeStorage(next));
      if (failure) return false;
      await reloadRepo();
      return true;
    },
  };
}

/** Founds the workspace again in new storage (`enbu storage refound`); resolves to where, or null. */
export function useRefound() {
  const { reloadRepo } = useSession();
  const action = useAction();
  return {
    ...action,
    refound: async (storage: string): Promise<RefoundResult | null> => {
      const done: { result: RefoundResult | null } = { result: null };
      const failure = await action.run(async () => {
        done.result = await backend.RefoundWorkspace(storage);
      });
      if (failure) return null;
      await reloadRepo();
      return done.result;
    },
  };
}
