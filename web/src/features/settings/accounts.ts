import type { AuthStatus } from "../../lib/types";

/**
 * The accounts the settings list: the one in use first, then the others
 * from the latest sign-in back. fromEnvironment marks an account GITHUB_TOKEN
 * signed in, which has no entry and so no actions.
 */
export function accountRows(status: AuthStatus | null) {
  const current = status?.authenticated ? (status.username ?? "") : "";
  const accounts = status?.accounts ?? [];
  const others = accounts.filter((account) => account !== current).toReversed();
  return {
    current,
    rows: current ? [current, ...others] : others,
    fromEnvironment: current !== "" && !accounts.includes(current),
  };
}
