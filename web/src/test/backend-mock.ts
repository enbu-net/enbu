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
    InitArtifact: vi.fn(async () => {}),
    EnrollArtifact: vi.fn(),
    InspectArtifactEnrollment: vi.fn(async () => ({})),
    AdmitArtifact: vi.fn(async () => {}),
    GetArtifacts: vi.fn(),
    GetArtifactHistory: vi.fn(),
    ResolveArtifactCandidate: vi.fn(async () => {}),
    ResolveArtifactControl: vi.fn(async () => {}),
    PushArtifacts: vi.fn(async () => {}),
    PullArtifact: vi.fn(async () => {}),
    RemoveArtifact: vi.fn(async () => {}),
    TrackArtifact: vi.fn(async () => {}),
    TrackDotenvArtifact: vi.fn(async () => {}),
    ReadArtifactDotenv: vi.fn(),
    SetDotenvEditorOpen: vi.fn(async () => {}),
    SaveArtifactDotenv: vi.fn(async () => ({ path: ".enbu-dotenv-test", temporary: "" })),
    PreviewArtifactRecovery: vi.fn(),
    RetryArtifactControl: vi.fn(async () => {}),
    RecoverArtifact: vi.fn(async () => {}),
    GetAuthStatus: vi.fn(async () => ({ authenticated: false, workspace_configured: false })),
    StartOAuthLogin: vi.fn(),
    GetOAuthLoginStatus: vi.fn(),
    CancelOAuthLogin: vi.fn(async () => {}),
    Logout: vi.fn(async () => {}),
    SwitchAccount: vi.fn(async () => {}),
    GetRepoStatus: vi.fn(async () => ({ has_remote: false })),
    BrowseRepository: vi.fn(async () => ({ has_remote: false })),
    SelectRepository: vi.fn(async () => ({ has_remote: false })),
    ListRepositories: vi.fn(async () => []),
    RemoveRepository: vi.fn(async () => {}),
    SuggestStorage: vi.fn(async () => ""),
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
    GetDisplayPreferences: vi.fn(async () => ({
      found: false,
      preferences: { theme: "", sidebarWidth: 0, fontSize: 0, clipboardClearSeconds: 0 },
    })),
    SaveDisplayPreferences: vi.fn(async () => {}),
    EnableDisplayCloseFlush: vi.fn(async () => {}),
    SetDisplayPreferencesBusy: vi.fn(async () => {}),
    CompleteDisplayCloseFlush: vi.fn(async () => false),
    GetAppVersion: vi.fn(async () => ""),
    CheckForUpdate: vi.fn(async () => ({ method: "development", current: "", available: false })),
    InstallUpdate: vi.fn(),
    RestartApp: vi.fn(async () => {}),
    GetSetupStatus: vi.fn(async () => ({
      action: "install",
      directory: "C:\\enbu",
      installed: false,
    })),
    InstallApp: vi.fn(),
    ChangeSetupDirectory: vi.fn(),
    LaunchInstalledApp: vi.fn(async () => {}),
  } satisfies Record<keyof Backend, unknown>;
}
