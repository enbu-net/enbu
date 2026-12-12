import type { AuthStatus } from "../../lib/types";

/** Whether founding in url needs a GitHub sign-in first: GHCR while signed out. */
export function needsGitHubSignIn(status: AuthStatus | null, url: string): boolean {
  return status?.authenticated === false && url.trim().toLowerCase().startsWith("oci://ghcr.io/");
}
