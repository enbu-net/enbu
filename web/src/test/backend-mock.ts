import { vi } from "vite-plus/test";
import type { Backend } from "../lib/backend";

/**
 * A Backend whose every method is a mock with a harmless default. Use it from
 * a vi.mock factory:
 *
 *   vi.mock("../lib/backend", async () => ({
 *     backend: (await import("../test/backend-mock")).createBackendMock(),
 *   }));
 */
export function createBackendMock() {
  return {
    GetAuthStatus: vi.fn(async () => ({ authenticated: false, workspace_configured: false })),
    StartOAuthLogin: vi.fn(),
    GetOAuthLoginStatus: vi.fn(),
    CancelOAuthLogin: vi.fn(async () => {}),
    Logout: vi.fn(async () => {}),
    SwitchAccount: vi.fn(async () => {}),
    GetRepoStatus: vi.fn(async () => ({ selected: false })),
    BrowseRepository: vi.fn(async () => ({ selected: false })),
    SelectRepository: vi.fn(async () => ({ selected: false })),
    ListRepositories: vi.fn(async () => []),
    RemoveRepository: vi.fn(async () => {}),
    Initialize: vi.fn(),
    SuggestStorage: vi.fn(async () => ""),
    SuggestDeviceName: vi.fn(async () => "test@device"),
    InviteCode: vi.fn(async () => "enbu1-test"),
    AcceptInvite: vi.fn(async () => {}),
    GetWorkspace: vi.fn(async () => ({
      workspace_id: "test-workspace",
      environments: [],
      hidden_environments: 0,
      variables: { environment: "", output: "", files: [] },
      conflicts: null,
    })),
    ListEnvironments: vi.fn(async () => []),
    CreateEnvironment: vi.fn(async () => {}),
    SwitchEnvironment: vi.fn(async () => {}),
    RenameEnvironment: vi.fn(async () => {}),
    DeleteEnvironment: vi.fn(async () => ({ purged: 0 })),
    PurgeIncarnation: vi.fn(async () => 0),
    ListVariables: vi.fn(async (env: string = "default", path: string = ".env") => ({
      environment: env,
      output: ".env",
      files: [{ path, variables: [] }],
    })),
    AddVariable: vi.fn(async () => {}),
    EditVariable: vi.fn(async () => {}),
    DeleteVariable: vi.fn(async () => {}),
    PullFiles: vi.fn(),
    ListConflicts: vi.fn(),
    ResolveConflicts: vi.fn(async () => {}),
    FileStatus: vi.fn(async (env: string = "default") => ({
      environment: env,
      output: ".env",
      files: [],
      set_aside: [],
    })),
    AddFile: vi.fn(async () => {}),
    PushFiles: vi.fn(async () => ({ pushed: [], merged: [], unmerged: [] })),
    RemoveFiles: vi.fn(async () => {}),
    ListHistory: vi.fn(async () => []),
    ExposedValues: vi.fn(async () => []),
    DiffHistory: vi.fn(async () => ({ added: [], removed: [], modified: [] })),
    ReviewRemovedRevision: vi.fn(async () => ({
      diff: { added: [], removed: [], modified: [] },
      baseline: "",
      kept: [],
    })),
    RestoreHistory: vi.fn(async () => {}),
    ListMembers: vi.fn(async () => []),
    ListJoinRequests: vi.fn(async () => []),
    ApproveMember: vi.fn(async () => {}),
    RejectJoinRequest: vi.fn(async () => 1),
    DeleteOldJoinRequests: vi.fn(async () => 0),
    RemoveMember: vi.fn(async () => {}),
    ListRoles: vi.fn(async () => []),
    SetRoles: vi.fn(async () => {}),
    RestrictEnvironment: vi.fn(async () => {}),
    GetIdentity: vi.fn(async () => ({
      backend: "keyring",
      algorithm: "MLKEM768-X25519",
      recipient: "age1pq1test",
      device_id: "d",
      fingerprint: "f",
    })),
    DiagnoseIdentity: vi.fn(async () => ({
      backend: "tpm",
      available: false,
      denied: false,
      fallback_available: true,
      keyring_locked: false,
    })),
    ChangeStorage: vi.fn(async () => {}),
    ControlUsage: vi.fn(async () => ({
      controls: 2,
      max_controls: 10000,
      bytes: 9000,
      max_bytes: 33554432,
      near_limit: false,
    })),
    RefoundWorkspace: vi.fn(async (storage: string) => ({
      storage: storage || "oci://ghcr.io/o/r-enbu-2",
      control_genesis: "sha384:g",
      carried: 1,
      left: 0,
    })),
    GetAppVersion: vi.fn(async () => ""),
    CheckForUpdate: vi.fn(async () => ({ method: "development", current: "", available: false })),
    InstallUpdate: vi.fn(),
    RestartApp: vi.fn(async () => {}),
  } satisfies Record<keyof Backend, unknown>;
}
