import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { OAuthState, type OAuthStart, type OAuthStatus } from "../../lib/types";

/** Where a sign-in stands, as the panel shows it. */
export type LoginStatus = {
  state: OAuthState;
  error?: DisplayError | undefined;
};

/** What a sign-in shows: the code to enter, how it goes, and the clock its countdown reads. */
export type LoginSnapshot = {
  start: OAuthStart | null;
  status: LoginStatus | null;
  error: DisplayError | null;
  starting: boolean;
  now: number;
};

export type LoginFlowDeps = {
  startLogin: () => Promise<OAuthStart>;
  loginStatus: (sessionId: string) => Promise<OAuthStatus>;
  cancelLogin: (sessionId: string) => Promise<void>;
  /** Runs once an auto-started sign-in completes; begin names its own. */
  onSuccess: () => Promise<unknown>;
  /** Starts the sign-in as soon as someone watches, as a screen that exists only for it does. */
  autoStart?: boolean;
  now?: () => number;
  /** Calls tick every ms milliseconds until the returned stop is called. */
  every?: (tick: () => void, ms: number) => () => void;
};

const pollMs = 1000;

function everyInterval(tick: () => void, ms: number): () => void {
  const timer = setInterval(tick, ms);
  return () => clearInterval(timer);
}

/** Whole seconds from now (milliseconds) until expiresAt, never below 0. */
export function secondsLeft(expiresAt: string, now: number): number {
  return Math.max(0, Math.ceil((new Date(expiresAt).getTime() - now) / 1000));
}

/** The state a pending sign-in shows once the backend answered with next. */
function pendingStatus(next: OAuthStatus): LoginStatus {
  return {
    state: next.state === OAuthState.$zero ? OAuthState.OAuthError : next.state,
    error: next.error ? toDisplayError(next.error) : undefined,
  };
}

/**
 * A GitHub sign-in as an external store: the browser completes the
 * authorization while the flow polls for the result, then calls onSuccess.
 * It holds the sign-in open only while someone subscribes: once the last
 * subscriber leaves, a sign-in in progress is cancelled and the flow starts
 * over, so a screen that closes leaves nothing running behind it.
 */
export function createLoginFlow(deps: LoginFlowDeps) {
  const now = deps.now ?? Date.now;
  const every = deps.every ?? everyInterval;
  const idle = (): LoginSnapshot => ({
    start: null,
    status: null,
    error: null,
    starting: false,
    now: now(),
  });
  const listeners = new Set<() => void>();
  let state = idle();
  // The sign-in in progress; a poll or start for another one is stale.
  let active: OAuthStart | null = null;
  let generation = 0;
  let polling = false;
  // What the sign-in in progress calls once it completes: the caller's newest.
  let onSuccess = deps.onSuccess;
  let stopTimer: (() => void) | null = null;

  function syncTimer() {
    const wanted =
      listeners.size > 0 && state.start !== null && state.status?.state === OAuthState.OAuthPending;
    if (wanted && !stopTimer) stopTimer = every(tick, pollMs);
    if (!wanted && stopTimer) {
      stopTimer();
      stopTimer = null;
    }
  }

  function set(patch: Partial<LoginSnapshot>) {
    state = { ...state, ...patch };
    syncTimer();
    for (const listener of listeners) listener();
  }

  function tick() {
    set({ now: now() });
    if (!polling) void poll();
  }

  async function poll() {
    const current = active;
    if (!current) return;
    polling = true;
    try {
      const next = await deps.loginStatus(current.session_id);
      if (active !== current) return;
      if (next.state !== OAuthState.OAuthSuccess) {
        set({ status: pendingStatus(next) });
        return;
      }
      active = null;
      set({ start: null, status: null });
    } catch (err) {
      if (active === current) {
        set({ status: { state: OAuthState.OAuthError, error: toDisplayError(err) } });
      }
      return;
    } finally {
      polling = false;
    }
    // Signed in: a failure to show it now belongs to the screen, not the finished sign-in.
    await onSuccess().catch((err: unknown) => set({ error: toDisplayError(err) }));
  }

  async function begin(then: () => Promise<unknown> = deps.onSuccess) {
    if (state.starting) return;
    onSuccess = then;
    const id = ++generation;
    set({ starting: true, error: null });
    try {
      const next = await deps.startLogin();
      if (id !== generation || listeners.size === 0) {
        await deps.cancelLogin(next.session_id);
        return;
      }
      active = next;
      set({ now: now(), start: next, status: { state: OAuthState.OAuthPending } });
    } catch (err) {
      if (id === generation) set({ error: toDisplayError(err) });
    } finally {
      if (id === generation) set({ starting: false });
    }
  }

  function reset() {
    active = null;
    set({ start: null, status: null, error: null });
  }

  async function cancel() {
    const current = active;
    active = null;
    if (current) await deps.cancelLogin(current.session_id);
    reset();
  }

  // The last subscriber left: nothing shows this sign-in any more.
  function detach() {
    generation++;
    const current = active;
    active = null;
    state = idle();
    syncTimer();
    if (current) {
      deps
        .cancelLogin(current.session_id)
        .catch((err: unknown) => console.error("cancelling sign-in failed", err));
    }
  }

  // An auto-start waits a microtask, so StrictMode's subscribe, unsubscribe and
  // subscribe again start one sign-in, not two whose answers may cross.
  function autoStart() {
    queueMicrotask(() => {
      if (listeners.size > 0 && !state.start && !state.starting) void begin();
    });
  }

  function subscribe(listener: () => void): () => void {
    listeners.add(listener);
    syncTimer();
    if (listeners.size === 1 && deps.autoStart) autoStart();
    return () => {
      listeners.delete(listener);
      if (listeners.size === 0) detach();
    };
  }

  return {
    subscribe,
    getSnapshot: () => state,
    begin,
    cancel,
    reset,
    clearError: () => set({ error: null }),
  };
}
