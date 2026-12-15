import { useState, useSyncExternalStore } from "react";
import { backend } from "../../lib/backend";
import { createLoginFlow, secondsLeft } from "./login-flow";

/**
 * Signs in with GitHub while the screen shows (see createLoginFlow). Signing
 * in with another account adds it beside the ones already signed in and makes
 * it the one in use. A sign-in started from begin calls the onSuccess of the
 * render that started it; an auto-started one calls the first render's.
 */
export type GitHubLogin = ReturnType<typeof useGitHubLogin>;

export function useGitHubLogin(
  onSuccess: () => Promise<unknown>,
  options: { autoStart?: boolean } = {},
) {
  const [flow] = useState(() =>
    createLoginFlow({
      startLogin: () => backend.StartOAuthLogin(),
      loginStatus: (sessionId) => backend.GetOAuthLoginStatus(sessionId),
      cancelLogin: (sessionId) => backend.CancelOAuthLogin(sessionId),
      onSuccess,
      autoStart: options.autoStart ?? false,
    }),
  );
  const state = useSyncExternalStore(flow.subscribe, flow.getSnapshot);
  return {
    start: state.start,
    status: state.status,
    error: state.error,
    starting: state.starting,
    expiresIn: state.start ? secondsLeft(state.start.expires_at, state.now) : 0,
    begin: () => flow.begin(onSuccess),
    cancel: flow.cancel,
    reset: flow.reset,
    clearError: flow.clearError,
  };
}
