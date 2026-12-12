import type { ArtifactBranch, ArtifactRow } from "../../lib/types";

// Highlight every entry that differs from at least one authenticated branch.
function shared(groups: string[][]) {
  const counts = new Map<string, number>();
  for (const list of groups) {
    for (const entry of new Set(list)) counts.set(entry, (counts.get(entry) ?? 0) + 1);
  }
  return (entry: string) => counts.get(entry) === groups.length;
}

export function compareBranches(branches: ArtifactBranch[]) {
  const bindings = branches.map((branch) =>
    branch.bindings.map(({ device, role, scope }) => JSON.stringify([device, role, scope])),
  );
  return {
    member: shared(branches.map((branch) => branch.members)),
    grant: shared(branches.map((branch) => branch.grants)),
    binding: shared(bindings),
    policy: new Set(branches.map((branch) => branch.policy)).size === 1,
  };
}

// The application still validates the selected ID, path and all local mappings.
export function collisions(rows: ArtifactRow[]) {
  const paths = new Set<string>();
  const duplicate = new Set<string>();
  for (const row of rows) {
    const path = row.path.toLowerCase();
    if (paths.has(path)) duplicate.add(path);
    paths.add(path);
  }
  return duplicate;
}
