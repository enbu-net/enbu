import { toDisplayError, type DisplayError } from "./app-error";
import type { AuthStatus } from "./types";

export type AuthRefreshOptions = {
  force?: boolean;
  /**
   * What the status depends on, such as the selected repository, has changed,
   * so a request already running may answer for the old state: fetch again
   * once it finishes. Such calls made meanwhile share that one fetch.
   */
  invalidate?: boolean;
};

type AuthRefresherOptions = {
  fetchStatus: () => Promise<AuthStatus>;
  setStatus: (status: AuthStatus) => void;
  /** Why the last read failed, or null once one succeeds; the status stays as it was. */
  setError: (error: DisplayError | null) => void;
  minIntervalMs?: number;
  now?: () => number;
};

export function createAuthRefresher({
  fetchStatus,
  setStatus,
  setError,
  minIntervalMs = 5000,
  now = Date.now,
}: AuthRefresherOptions) {
  let lastStartedAt = 0;
  let inFlight: Promise<void> | null = null;
  let followUp: Promise<void> | null = null;

  async function refresh(options: AuthRefreshOptions = {}): Promise<void> {
    if (inFlight && options.invalidate) {
      followUp ??= inFlight.then(() => {
        followUp = null;
        return refresh({ force: true });
      });
      return followUp;
    }
    if (inFlight) {
      return inFlight;
    }

    const current = now();
    if (!options.force && lastStartedAt > 0 && current - lastStartedAt < minIntervalMs) {
      return;
    }

    lastStartedAt = current;
    const run = fetchStatus()
      .then(setStatus)
      .then(() => setError(null))
      .catch((err: unknown) => setError(toDisplayError(err)))
      .finally(() => {
        if (inFlight === run) {
          inFlight = null;
        }
      });
    inFlight = run;
    return run;
  }

  return { refresh };
}

export type AuthSnapshot = {
  /** undefined until the first answer, and again once the repository it answered for changed. */
  status: AuthStatus | undefined;
  /** Why the last read failed, such as a locked keyring; the status stays as it was. */
  error: DisplayError | null;
};

/**
 * The sign-in status as an external store (useSyncExternalStore): the first
 * subscriber reads it, focusing the window reads it again (throttled), and
 * refresh reads it again with createAuthRefresher's
 * sharing and throttling.
 */
export function createAuthStore(
  fetchStatus: () => Promise<AuthStatus>,
  { target = window, minIntervalMs }: { target?: Window; minIntervalMs?: number } = {},
) {
  let snapshot: AuthSnapshot = { status: undefined, error: null };
  const listeners = new Set<() => void>();
  const set = (patch: Partial<AuthSnapshot>) => {
    snapshot = { ...snapshot, ...patch };
    for (const listener of listeners) listener();
  };
  const { refresh } = createAuthRefresher({
    fetchStatus,
    setStatus: (status) => set({ status }),
    setError: (error) => set({ error }),
    ...(minIntervalMs === undefined ? {} : { minIntervalMs }),
  });
  // Coming back to the app may mean the person signed in or out elsewhere.
  const onFocus = () => void refresh();
  return {
    refresh,
    getSnapshot: () => snapshot,
    /** Drops the status: the repository it answered for is no longer the selected one. */
    forget: () => set({ status: undefined }),
    subscribe: (listener: () => void): (() => void) => {
      listeners.add(listener);
      if (listeners.size === 1) {
        target.addEventListener("focus", onFocus);
        void refresh({ force: true });
      }
      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) target.removeEventListener("focus", onFocus);
      };
    },
  };
}
