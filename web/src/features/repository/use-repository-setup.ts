import { toDisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { useSession } from "../../lib/session";
import { useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";

export function useRepositorySetup(path: string) {
  const { reloadAll } = useSession();
  const action = useAction();
  const suggestion = useQuery(path, () =>
    backend.SuggestStorage().catch((err: unknown) => {
      if (toDisplayError(err).code === "not_authenticated") return "";
      throw err;
    }),
  );
  return {
    action,
    suggested: suggestion.data ?? null,
    suggestionError: suggestion.error,
    suggestAgain: suggestion.reload,
    checkAgain: () =>
      action.run(async () => {
        await reloadAll();
        await suggestion.reload();
      }),
    create: (storage: string) =>
      action.run(async () => {
        await backend.InitArtifact(path, storage);
        await reloadAll();
      }),
  };
}
