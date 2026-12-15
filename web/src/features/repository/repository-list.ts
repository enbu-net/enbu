import { folderName } from "../../lib/paths";
import type { RepoInfo } from "../../lib/types";

/** How the sidebar names a repository: owner/repo, or its folder without a GitHub remote. */
export function repositoryName(repo: RepoInfo): string {
  return repo.owner ? `${repo.owner}/${repo.repo}` : (repo.path ?? "");
}

/** A repository named in a short list: owner/repo, or the last folder of its path. */
export function shortRepositoryName(repo: RepoInfo): string {
  return repo.owner && repo.repo ? `${repo.owner}/${repo.repo}` : folderName(repo.path);
}

/**
 * Each repository once, in the backend's order. The backend gives every
 * repository one canonical path (letter case on Windows, Unicode
 * normalization on macOS), so paths compare as they are: folding case here
 * would merge two repositories on Linux.
 */
export function uniqueRepositories(list: RepoInfo[]): RepoInfo[] {
  const seen = new Set<string | undefined>();
  return list.filter((item) => {
    if (seen.has(item.path)) return false;
    seen.add(item.path);
    return true;
  });
}
