import { useState } from "react";
import { toDisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { useSession } from "../../lib/session";
import type { InitResult } from "../../lib/types";
import { useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";
import type { SetupStep } from "./setup-step";
import { useDeviceName } from "./use-device-name";

/** No storage: Initialize suggests one, or joins the one enbu.toml names. */
const noStorage = "";

/** The operations of `enbu init` in a selected folder: found, join with an invite, or join enbu.toml's. */
export function useRepositorySetup(step: SetupStep) {
  const { reloadAll, repo } = useSession();
  const action = useAction();
  const [done, setDone] = useState<InitResult | null>(null);
  const [name, setName] = useDeviceName();
  const suggestion = useQuery(step === "found" ? "storage-suggestion" : null, () =>
    backend.SuggestStorage().catch((err: unknown) => {
      // Signed out is no default; any other failure is shown.
      if (toDisplayError(err).code === "not_authenticated") return "";
      throw err;
    }),
  );

  async function initialize(storage: string, acceptNewGenesis: boolean) {
    const result = await backend.Initialize(storage, acceptNewGenesis, name.trim());
    // Founding leaves the person something to do first. A device waiting for
    // approval goes on to the dashboard, which waits with it.
    if (result.founded || result.replaced_genesis) setDone(result);
    else await reloadAll();
  }

  return {
    action,
    done,
    name,
    setName,
    continueAfterDone: reloadAll,
    /** null while asking, "" when no signed-in account can supply a default. */
    suggested: suggestion.data ?? null,
    /** Why no default could be looked up, other than being signed out. */
    suggestionError: suggestion.error,
    suggestAgain: suggestion.reload,
    foundArtifact: (storage: string) =>
      action.run(async () => {
        if (!repo?.path) return;
        await backend.InitArtifact(repo.path, storage);
        await reloadAll();
      }),
    found: (storage: string) => action.run(() => initialize(storage, false)),
    join: (code: string) =>
      action.run(async () => {
        await backend.AcceptInvite(code);
        await initialize(noStorage, false);
      }),
    joinConfigured: (acceptNewGenesis: boolean) =>
      action.run(() => initialize(noStorage, acceptNewGenesis)),
    checkAgain: () =>
      action.run(async () => {
        await reloadAll();
        await suggestion.reload();
      }),
  };
}

export type RepositorySetupState = ReturnType<typeof useRepositorySetup>;
