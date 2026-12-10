// The preview backend: accounts, repositories, the device and the app.
import type {
  ControlUsage,
  RefoundResult,
  UpdateStatus,
  AuthStatus,
  IdentityDiagnosis,
  InitResult,
  OAuthStart,
  OAuthStatus,
  PublicInfo,
  RepoInfo,
} from "./types";
import { InitMode, noRepo, OAuthState, UpdateMethod } from "./types";
import { createAppError } from "./app-error";
import type { Backend } from "./backend";
import { mockRepoHistory, mockSignInAccount, mock, selfMember } from "./mock-state";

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
    return accountMethods.GetRepoStatus();
  },

  async SelectRepository(path: string): Promise<RepoInfo> {
    mock.selectedRepoPath = path;
    return accountMethods.GetRepoStatus();
  },

  async InviteCode(): Promise<string> {
    return "enbu1-demo-invite-code";
  },

  async AcceptInvite(code: string): Promise<void> {
    if (!code.trim().startsWith("enbu1-")) throw createAppError("invite_invalid");
  },

  async SuggestDeviceName(): Promise<string> {
    return "you@laptop";
  },

  async Initialize(storage: string, _acceptNewGenesis: boolean, name: string): Promise<InitResult> {
    return {
      public_key: "age1demo...",
      environment: "development",
      workspace_id: "3f2b8c1e-9a4d-4e6b-8c2f-1a5d7e9b0c3d",
      control_genesis: "",
      key_created: true,
      mode: InitMode.InitModeInitialize,
      has_content: false,
      can_decrypt: null,
      device_id: selfMember().device_id,
      fingerprint: selfMember().fingerprint,
      name: name || "you@laptop",
      pending: false,
      storage: storage || "oci://ghcr.io/enbu-net/enbu-enbu",
      ...(storage ? {} : { ghcr_owner: "enbu-net", ghcr_package: "enbu-enbu" }),
      founded: true,
      warnings: [],
    };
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
    const self = selfMember();
    return {
      backend: "keyring",
      algorithm: "MLKEM768-X25519",
      recipient: "age1pq1demo...",
      device_id: self.device_id,
      fingerprint: self.fingerprint,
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
  async ChangeStorage(storage: string): Promise<void> {
    const repo = mockRepoHistory.find((entry) => entry.path === mock.selectedRepoPath);
    if (repo) repo.storage = storage;
  },
  async ControlUsage(): Promise<ControlUsage> {
    return {
      controls: 42,
      max_controls: 10000,
      bytes: 210_000,
      max_bytes: 32 << 20,
      near_limit: false,
    };
  },
  async RefoundWorkspace(storage: string): Promise<RefoundResult> {
    const repo = mockRepoHistory.find((entry) => entry.path === mock.selectedRepoPath);
    const next = storage || `${repo?.storage ?? "oci://ghcr.io/demo/app-enbu"}-2`;
    if (repo) repo.storage = next;
    return { storage: next, control_genesis: "sha384:demo", carried: 1, left: 0 };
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
} satisfies Partial<Backend>;
