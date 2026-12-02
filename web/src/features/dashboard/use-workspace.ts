import type { DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type { ConflictSet, EnvInfo, VariablesResponse, WorkspaceResponse } from "../../lib/types";
import { useQuery } from "../../lib/use-query";

/** The environment to show: the one asked for while it exists, else the current one, else the first. */
export function resolveWorkspaceEnvironment(requested: string, environments: EnvInfo[]) {
  if (requested && environments.some((environment) => environment.name === requested)) {
    return requested;
  }
  return (
    environments.find((environment) => environment.current)?.name ?? environments[0]?.name ?? ""
  );
}

export type WorkspaceData = {
  workspaceID: string;
  environments: EnvInfo[];
  /** How many environments the policy does not let this device read. */
  hiddenEnvironments: number;
  currentEnvironment: string;
  /** The key-value files of the environment and their variables. */
  variables: VariablesResponse | null;
  /** Set while concurrent edits stop reading until someone chooses a value. */
  conflicts: ConflictSet | null;
};

export type Workspace = WorkspaceData & {
  loading: boolean;
  error: DisplayError | null;
  setError: (error: DisplayError | null) => void;
  /**
   * Reloads the selected environment and its secrets from the same snapshot.
   * The current error stays up until the answer arrives, so a screen that
   * polls (waiting for approval) does not flicker.
   */
  refresh: () => Promise<void>;
};

export const emptyWorkspace: WorkspaceData = {
  workspaceID: "",
  environments: [],
  hiddenEnvironments: 0,
  currentEnvironment: "",
  variables: null,
  conflicts: null,
};

/** What the screens show of a snapshot: its environments sorted by name. */
export function workspaceFromSnapshot(snapshot: WorkspaceResponse): WorkspaceData {
  return {
    workspaceID: snapshot.workspace_id,
    environments: snapshot.environments.toSorted((a, b) => a.name.localeCompare(b.name)),
    hiddenEnvironments: snapshot.hidden_environments,
    currentEnvironment: snapshot.variables.environment,
    variables: snapshot.variables,
    conflicts: snapshot.conflicts,
  };
}

/** The environments and secrets of the selected repository. */
export function useWorkspace(repoPath: string): Workspace {
  const query = useQuery(repoPath || null, async () =>
    workspaceFromSnapshot(await backend.GetWorkspace(repoPath)),
  );
  return {
    ...(query.data ?? emptyWorkspace),
    loading: query.loading,
    error: query.error,
    setError: query.setError,
    refresh: query.reload,
  };
}
