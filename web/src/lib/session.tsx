import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import type { DisplayError } from "./app-error";
import { backend } from "./backend";
import { createAuthRefresher, type AuthRefreshOptions } from "./auth-refresh";
import type { AuthStatus, RepoInfo } from "./types";
import { useQuery } from "./use-query";

/**
 * What every screen needs to know: who is signed in and which repository the
 * app works on. Screens change the repository through setRepo, so the sidebar,
 * the setup flow and the dashboard never disagree about it.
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
  // undefined until the first answer.
  const [status, setStatus] = useState<AuthStatus | undefined>(undefined);
  const [statusError, setStatusError] = useState<DisplayError | null>(null);
  const repoQuery = useQuery("repo", () => backend.GetRepoStatus());
  const repo = repoQuery.data ?? null;
  const error = statusError ?? repoQuery.error;
  const { reload: reloadRepo, setData: setRepoState } = repoQuery;

  const refresher = useRef(
    createAuthRefresher({
      fetchStatus: () => backend.GetAuthStatus(),
      setStatus,
      setError: setStatusError,
    }),
  );
  const refresh = useCallback(
    (options?: AuthRefreshOptions) => refresher.current.refresh(options),
    [],
  );

  // Whether a workspace is configured depends on the repository.
  const setRepo = useCallback(
    (next: RepoInfo) => {
      setRepoState(next);
      // The answer for another repository does not decide this one's screen.
      setStatus(undefined);
      void refresh({ force: true, invalidate: true });
    },
    [refresh, setRepoState],
  );

  const reloadAll = useCallback(async () => {
    await Promise.all([refresh({ force: true, invalidate: true }), reloadRepo()]);
  }, [refresh, reloadRepo]);

  useEffect(() => {
    void refresh({ force: true });
    const onFocus = () => void refresh();
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [refresh]);

  const session = useMemo(
    () => ({
      status: status ?? null,
      loading: error === null && (status === undefined || repo === null),
      error,
      repo,
      refresh,
      setRepo,
      reloadRepo,
      reloadAll,
    }),
    [status, error, repo, refresh, setRepo, reloadRepo, reloadAll],
  );
  return <SessionContext.Provider value={session}>{children}</SessionContext.Provider>;
}
