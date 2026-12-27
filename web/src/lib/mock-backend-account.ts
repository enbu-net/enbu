// The preview backend: accounts, repositories, the device and the app.
import type {
  UpdateStatus,
  AuthStatus,
  IdentityDiagnosis,
  OAuthStart,
  OAuthStatus,
  PublicInfo,
  RepoInfo,
  SetupStatus,
} from "./types";
import { noRepo, OAuthState, UpdateMethod } from "./types";
import { createAppError } from "./app-error";
import type { Backend } from "./backend";
import { defaultSetupDirectory, mockRepoHistory, mockSignInAccount, mock } from "./mock-state";

export const accountMethods = {
  async GetAuthStatus(): Promise<AuthStatus> {
    return {
      authenticated: mock.currentAccount !== "",
      username: mock.currentAccount,
      accounts: [...mock.accounts],
      workspace_configured: true,
    };
  },

  async StartOAuthLogin(): Promise<OAuthStart> {
    mock.signIn = { session: `mock-sign-in-${++mock.signInCount}`, polls: 0 };
    return {
      session_id: mock.signIn.session,
      expires_at: new Date(Date.now() + 15 * 60 * 1000).toISOString(),
      // Nothing to enter anywhere: the preview completes the sign-in itself,
      // and its "open in browser" link points back at the preview.
      user_code: "PREVIEW",
      verification_uri: globalThis.location.href,
    };
  },

  async GetOAuthLoginStatus(sessionID: string): Promise<OAuthStatus> {
    if (mock.signIn?.session !== sessionID) {
      throw createAppError("authentication_expired");
    }
    if (++mock.signIn.polls < 2) return { state: OAuthState.OAuthPending };
    mock.signIn = null;
    if (!mock.accounts.includes(mockSignInAccount)) mock.accounts.push(mockSignInAccount);
    mock.currentAccount = mockSignInAccount;
    return { state: OAuthState.OAuthSuccess, username: mockSignInAccount };
  },

  async CancelOAuthLogin(sessionID: string): Promise<void> {
    if (mock.signIn?.session === sessionID) mock.signIn = null;
  },

  async Logout(login: string): Promise<void> {
    const gone = login || mock.currentAccount;
    mock.accounts = mock.accounts.filter((account) => account !== gone);
    if (gone === mock.currentAccount) mock.currentAccount = mock.accounts.at(-1) ?? "";
  },

  async SwitchAccount(login: string): Promise<void> {
    if (!mock.accounts.includes(login)) throw createAppError("invalid_argument");
    mock.currentAccount = login;
  },

  async GetRepoStatus(): Promise<RepoInfo> {
    const selected = mockRepoHistory.find((repo) => repo.path === mock.selectedRepoPath);
    return selected ? Object.assign({}, selected) : Object.assign({}, noRepo);
  },

  async BrowseRepository(): Promise<RepoInfo> {
    mock.selectedRepoPath = mockRepoHistory[0]?.path ?? "";
    return accountMethods.GetRepoStatus();
  },

  async SelectRepository(path: string): Promise<RepoInfo> {
    mock.selectedRepoPath = path;
    return accountMethods.GetRepoStatus();
  },

  async SuggestStorage(): Promise<string> {
    return "oci://ghcr.io/enbu-net/enbu-enbu";
  },

  async ListRepositories(): Promise<RepoInfo[]> {
    return [...mockRepoHistory];
  },
  async RemoveRepository(path: string): Promise<void> {
    const idx = mockRepoHistory.findIndex((r) => r.path === path);
    if (idx >= 0) mockRepoHistory.splice(idx, 1);
    if (mock.selectedRepoPath === path) mock.selectedRepoPath = "";
  },
  async GetIdentity(): Promise<PublicInfo> {
    return {
      backend: "keyring",
      algorithm: "MLKEM768-X25519",
      recipient: "age1pq1demo...",
      device_id: "ab".repeat(48),
      fingerprint: "ab".repeat(24),
    };
  },
  async DiagnoseIdentity(): Promise<IdentityDiagnosis> {
    return {
      backend: "tpm",
      available: false,
      denied: false,
      fallback_available: true,
      keyring_locked: false,
    };
  },
  async GetDisplayPreferences() {
    return {
      found: false,
      preferences: { theme: "", sidebarWidth: 0, fontSize: 0, clipboardClearSeconds: 0 },
    };
  },
  async SaveDisplayPreferences(): Promise<void> {},
  async EnableDisplayCloseFlush(): Promise<void> {},
  async SetDisplayPreferencesBusy(): Promise<void> {},
  async CompleteDisplayCloseFlush(): Promise<boolean> {
    return false;
  },
  async GetAppVersion(): Promise<string> {
    return "";
  },
  // The preview is not a release; it has nothing to update.
  async CheckForUpdate(): Promise<UpdateStatus> {
    return { method: UpdateMethod.MethodDevelopment, current: "", available: false };
  },
  async InstallUpdate(): Promise<UpdateStatus> {
    throw createAppError("invalid_argument");
  },
  async RestartApp(): Promise<void> {
    throw createAppError("invalid_argument");
  },
  // The preview plays the Windows setup program at /setup.
  async GetSetupStatus(): Promise<SetupStatus> {
    return mockSetupStatus();
  },
  async InstallApp(): Promise<SetupStatus> {
    mock.setupInstalled = true;
    return mockSetupStatus();
  },
  async ChangeSetupDirectory(): Promise<SetupStatus> {
    mock.setupDirectory =
      mock.setupDirectory === defaultSetupDirectory ? "D:\\Apps\\enbu" : defaultSetupDirectory;
    return mockSetupStatus();
  },
  async LaunchInstalledApp(): Promise<void> {},
} satisfies Partial<Backend>;

function mockSetupStatus(): SetupStatus {
  return {
    action: mock.setupInstalled ? "reinstall" : "install",
    directory: mock.setupDirectory,
    installed: mock.setupInstalled,
  };
}
