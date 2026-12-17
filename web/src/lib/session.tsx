import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react";
import type { DisplayError } from "./app-error";
import { backend } from "./backend";
import { createAuthStore, type AuthRefreshOptions } from "./auth-refresh";
import type { AuthStatus, RepoInfo } from "./types";
import { useQuery } from "./use-query";

/**
 * What every screen needs to know: who is signed in and which repository the
 * app works on. Screens change the repository through setRepo, so the sidebar,
 * the setup flow and the file list never disagree about it.
 */
export type Session = {
  status: AuthStatus | null;
  loading: boolean;
  /**
   * Why the sign-in or the selected repository could not be read, such as a
   * locked keyring. Screens show it instead of guessing "signed out" or "no
   * repository".
   */
  error: DisplayError | null;
  /** A retained repository is not authoritative when its refresh failed. */
  repoError: DisplayError | null;
  /** The selected repository, without a path when none is; null until it has been loaded. */
  repo: RepoInfo | null;
  refresh: (options?: AuthRefreshOptions) => Promise<void> | undefined;
  /** Shows a repository the backend just selected or set up. */
  setRepo: (repo: RepoInfo) => void;
  reloadRepo: () => Promise<void>;
  /** Reads the sign-in and the repository again, after an account or a workspace changed. */
  reloadAll: () => Promise<void>;
};

export const SessionContext = createContext<Session>({
  status: null,
  loading: true,
  error: null,
  repoError: null,
  repo: null,
  refresh: async () => {},
  setRepo: () => {},
  reloadRepo: async () => {},
  reloadAll: async () => {},
});

export function useSession() {
  return useContext(SessionContext);
}

export function SessionProvider({ children }: { children: ReactNode }) {
  const [auth] = useState(() => createAuthStore(() => backend.GetAuthStatus()));
  const { status, error: statusError } = useSyncExternalStore(auth.subscribe, auth.getSnapshot);
  const repoQuery = useQuery("repo", () => backend.GetRepoStatus());
  const repo = repoQuery.data ?? null;
  const { error: repoError } = repoQuery;
  const error = statusError ?? repoError;
  const { reload: reloadRepo, setData: setRepoState } = repoQuery;

  const { refresh } = auth;

  // Whether a workspace is configured depends on the repository.
  const setRepo = useCallback(
    (next: RepoInfo) => {
      setRepoState(next);
      // The answer for another repository does not decide this one's screen.
      auth.forget();
      void refresh({ force: true, invalidate: true });
    },
    [auth, refresh, setRepoState],
  );

  const reloadAll = useCallback(async () => {
    await Promise.all([refresh({ force: true, invalidate: true }), reloadRepo()]);
  }, [refresh, reloadRepo]);

  const session = useMemo(
    () => ({
      status: status ?? null,
      loading: error === null && (status === undefined || repo === null),
      error,
      repoError,
      repo,
      refresh,
      setRepo,
      reloadRepo,
      reloadAll,
    }),
    [status, error, repoError, repo, refresh, setRepo, reloadRepo, reloadAll],
  );
  return <SessionContext.Provider value={session}>{children}</SessionContext.Provider>;
}
