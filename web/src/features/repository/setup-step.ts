import type { AuthStatus, RepoInfo } from "../../lib/types";

/**
 * The step a selected folder still needs before enbu can manage it, if any:
 * founding a workspace, or joining the one enbu.toml names. Any folder will
 * do; Git is not needed.
 */
export type SetupStep = "found" | "join";

export function setupStep(repo: RepoInfo): SetupStep | null {
  if (repo.initialized) return null;
  return repo.storage_configured ? "join" : "found";
}

/** Whether founding in url needs a GitHub sign-in first: GHCR while signed out. */
export function needsGitHubSignIn(status: AuthStatus | null, url: string): boolean {
  return status?.authenticated === false && url.trim().toLowerCase().startsWith("oci://ghcr.io/");
}
