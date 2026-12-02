import { useState } from "react";
import { backend } from "../../lib/backend";
import { useSession } from "../../lib/session";
import type { RepoInfo } from "../../lib/types";
import { useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";
import { uniqueRepositories } from "./repository-list";

/** How many of the repositories opened before the welcome screen lists, in the sidebar's order. */
const recentLimit = 8;

/** The repositories enbu knows on this device, loaded again when the active one changes. */
export function useRepositories(activePath: string) {
  return useQuery(`repositories:${activePath}`, async () =>
    uniqueRepositories(await backend.ListRepositories()),
  );
}

/** The repositories opened before, for the welcome screen; none when they cannot be read. */
export function useRecentRepositories() {
  // The list is a shortcut; without it the start actions still work.
  return useQuery("recent-repositories", async () =>
    (await backend.ListRepositories().catch(() => []))
      .filter((repo) => repo.path)
      .slice(0, recentLimit),
  ).data;
}

/**
 * Opens a repository: from the folder picker (a cancelled picker selects
 * nothing) or by its path. onOpened runs once one is open, the current one
 * included.
 */
export function useOpenRepository(onOpened: () => void = () => {}) {
  const { repo, setRepo } = useSession();
  const action = useAction();
  const open = (choose: () => Promise<RepoInfo | null>) =>
    action.run(async () => {
      const next = await choose();
      if (next?.path) setRepo(next);
      if (next === null || next.path) onOpened();
    });
  return {
    ...action,
    browse: () => open(() => backend.BrowseRepository()),
    select: (path: string) =>
      open(async () => (path === repo?.path ? null : backend.SelectRepository(path))),
  };
}

/**
 * Forgets a repository after the person confirms; removing the active one
 * selects whatever the backend falls back to.
 */
export function useRepositoryRemoval(activePath: string, reload: () => Promise<void>) {
  const { setRepo } = useSession();
  const action = useAction();
  const [pending, setPending] = useState<RepoInfo | null>(null);
  async function confirm() {
    if (!pending) return;
    const removedPath = pending.path ?? "";
    setPending(null);
    await action.run(async () => {
      await backend.RemoveRepository(removedPath);
      if (removedPath === activePath) setRepo(await backend.GetRepoStatus());
      await reload();
    });
  }
  return { ...action, pending, setPending, confirm };
}
