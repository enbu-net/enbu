import { vi } from "vite-plus/test";
import type { Workspace } from "../features/dashboard/use-workspace";
import type { EnvInfo } from "../lib/types";

/** A loaded workspace whose refresh is a mock. */
export function testWorkspace(environments: EnvInfo[], hiddenEnvironments = 0): Workspace {
  return {
    workspaceID: "test-workspace",
    environments,
    hiddenEnvironments,
    currentEnvironment: environments.find((env) => env.current)?.name ?? "",
    secrets: null,
    conflicts: null,
    loading: false,
    error: null,
    setError: vi.fn(),
    refresh: vi.fn(async () => {}),
    recheck: vi.fn(async () => {}),
  };
}
