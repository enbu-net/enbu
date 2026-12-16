import { toDisplayError, type DisplayError } from "./app-error";
import type { AuthStatus } from "./types";
import { createStore, listenWhileWatched } from "./store";

export type AuthRefreshOptions = {
  force?: boolean;
  /**
   * What the status depends on, such as the selected repository, has changed,
   * so discard the answer of a request already running and fetch again once
   * it finishes. Such calls made meanwhile share that one fetch.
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
  let generation = 0;
  let inFlight: Promise<void> | null = null;
  let followUp: Promise<void> | null = null;

  async function refresh(options: AuthRefreshOptions = {}): Promise<void> {
    if (inFlight && options.invalidate) {
      generation++;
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
    const readGeneration = ++generation;
    const acceptStatus = (status: AuthStatus) => {
      if (readGeneration !== generation) return;
      setStatus(status);
      setError(null);
    };
    const run = fetchStatus()
      .then(acceptStatus)
      .catch((err: unknown) => {
        if (readGeneration === generation) setError(toDisplayError(err));
      })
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
  // Coming back to the app may mean the person signed in or out elsewhere.
  const focus = listenWhileWatched(target, "focus", () => void refresh());
  const store = createStore<AuthSnapshot>(
    { status: undefined, error: null },
    {
      start: () => {
        focus.start();
        void refresh({ force: true });
      },
      stop: focus.stop,
    },
  );
  const { refresh } = createAuthRefresher({
    fetchStatus,
    setStatus: (status) => store.set({ status }),
    setError: (error) => store.set({ error }),
    ...(minIntervalMs === undefined ? {} : { minIntervalMs }),
  });
  return {
    refresh,
    getSnapshot: store.get,
    /**
     * Drops the status and why its last read failed: the repository they
     * answered for is no longer the selected one.
     */
    forget: () => store.set({ status: undefined, error: null }),
    subscribe: store.subscribe,
  };
}
