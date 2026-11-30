import type {
  UpdateMethod,
  UpdateStatus,
  AuthStatus,
  ConflictSet,
  Diff,
  RemovalReview,
  EnvInfo,
  EnvironmentDeletion,
  ExposedValue,
  HistoryEntry,
  IdentityDiagnosis,
  FileState,
  FilesStatus,
  PushResult,
  EnvironmentTarget,
  InitResult,
  JoinRequestInfo,
  MemberInfo,
  RoleInfo,
  OAuthStart,
  OAuthStatus,
  PublicInfo,
  RepoInfo,
  SecretChoice,
  SecretsResponse,
  WorkspaceResponse,
  WrittenFile,
} from "./types";
import { noRepo } from "./types";
import { createAppError } from "./app-error";
import type { Backend } from "./backend";

const previewUsername = "yashikota";

/** The names the real backend accepts (config.ValidEnvironmentName). */
export function validEnvironmentName(name: string): boolean {
  return name.length <= 100 && /^[A-Za-z0-9_.-]+$/.test(name) && !name.endsWith(".");
}

let mockEnvs: EnvInfo[] = [
  { name: "development", current: true },
  { name: "production", current: false },
  { name: "staging", current: false },
];

let mockSecretsByEnv: Record<string, { key: string; value: string }[]> = {
  development: [
    { key: "API_KEY", value: "sk-demo-abc123" },
    { key: "DATABASE_URL", value: "postgres://localhost:5432/enbu" },
    { key: "SECRET_TOKEN", value: "tok-enbu-xyz789" },
  ],
  production: [
    { key: "API_KEY", value: "sk-prod-abc123" },
    { key: "DATABASE_URL", value: "postgres://prod.example.com:5432/enbu" },
    { key: "SECRET_TOKEN", value: "tok-prod-xyz789" },
  ],
  staging: [
    { key: "API_KEY", value: "sk-stg-abc123" },
    { key: "DATABASE_URL", value: "postgres://staging.example.com:5432/enbu" },
  ],
};

// The files of each environment and how the preview's folder compares with
// them: development shows a change to push and one to pull.
let mockFilesByEnv: Record<string, FileState[]> = {
  development: [
    { path: ".env", state: "synced" },
    { path: "certs/dev.pem", state: "changed" },
    { path: "config/app.json", state: "outdated" },
  ],
  production: [{ path: ".env", state: "synced" }],
  staging: [{ path: ".env", state: "synced" }],
};

function filesForEnv(env: string): FileState[] {
  return (mockFilesByEnv[env || currentEnvName()] ??= []);
}

// Staging shows what two people editing one secret at the same time looks like.
let mockConflictsByEnv: Record<string, ConflictSet> = {
  staging: {
    environment: "staging",
    id: "mock-conflict",
    heads: ["mock-head-a", "mock-head-b"],
    conflicts: [
      {
        key: "API_KEY",
        candidates: [
          { value: "sk-stg-abc123", deleted: false },
          { value: "sk-stg-rotated", deleted: false },
        ],
      },
    ],
  },
};

// Each environment's past contents, oldest first; the last is the current one.
const mockHistoryByEnv: Record<string, { timestamp: string; secrets: Record<string, string> }[]> = {
  development: [
    {
      timestamp: "2026-10-01T09:00:00Z",
      secrets: { API_KEY: "sk-demo-old", DATABASE_URL: "postgres://localhost:5432/enbu" },
    },
    {
      timestamp: "2026-10-05T14:20:00Z",
      secrets: {
        API_KEY: "sk-demo-abc123",
        DATABASE_URL: "postgres://localhost:5432/enbu",
        SECRET_TOKEN: "tok-enbu-xyz789",
      },
    },
  ],
};

function diffSecrets(from: Record<string, string>, to: Record<string, string>): Diff {
  const keys = (record: Record<string, string>) => Object.keys(record).sort();
  return {
    added: keys(to).filter((key) => !(key in from)),
    removed: keys(from).filter((key) => !(key in to)),
    modified: keys(to).filter((key) => key in from && from[key] !== to[key]),
  };
}

let mockMembers: MemberInfo[] = [
  {
    device_id: "aabbccdd".repeat(8),
    fingerprint: "aabb-ccdd-aabb-ccdd-aabb",
    name: "you@laptop",
    recipient: "age1pq1demo-self",
    algorithm: "p256",
    manages_members: true,
    roles: [{ role: "admin" }, { role: "member" }],
    self: true,
  },
  {
    device_id: "11223344".repeat(8),
    fingerprint: "1122-3344-1122-3344-1122",
    name: "sato@desktop",
    recipient: "age1pq1demo-peer",
    algorithm: "ed25519",
    manages_members: false,
    roles: [{ role: "member" }],
    self: false,
  },
];

let mockJoinRequests: JoinRequestInfo[] = [
  {
    device_id: "55667788".repeat(8),
    fingerprint: "5566-7788-5566-7788-5566",
    name: "suzuki@MacBook-Air",
    recipient: "age1pq1demo-request",
    algorithm: "p256",
    requested_at: "2026-10-06T09:30:00Z",
  },
];

const mockRepoHistory: RepoInfo[] = [
  {
    path: "/demo/enbu",
    workspace_id: "3f2b8c1e-9a4d-4e6b-8c2f-1a5d7e9b0c3d",
    owner: "enbu-net",
    repo: "enbu",
    initialized: true,
    has_remote: true,
    storage_configured: true,
    storage: "oci://ghcr.io/enbu-net/enbu-enbu",
  },
];
let mockSelectedRepoPath = mockRepoHistory[0]?.path ?? "";

function currentEnvName(): string {
  return mockEnvs.find((e) => e.current)?.name ?? "development";
}

function secretsForEnv(env: string): { key: string; value: string }[] {
  const name = env || currentEnvName();
  return (mockSecretsByEnv[name] ??= []);
}

// Two signed-in accounts, so the preview shows switching and signing out.
let mockAccounts = ["octocat", previewUsername];
let mockCurrentAccount = previewUsername;
// A sign-in the preview pretends to complete after two polls, adding this account.
const mockSignInAccount = "mona";
let mockSignIn: { session: string; polls: number } | null = null;
let mockSignInCount = 0;

/** Rejects a change made on the screen of another repository or environment, as desktop.Service does. */
function checkShown(repoPath: string, target: EnvironmentTarget) {
  const repo = mockRepoHistory.find((entry) => entry.path === mockSelectedRepoPath);
  const env = mockEnvs.find((entry) => entry.name === target.environment);
  if (
    repo?.path !== repoPath ||
    repo.workspace_id !== target.workspace_id ||
    !env ||
    (env.incarnation ?? "") !== target.incarnation
  ) {
    throw createAppError("conflict");
  }
}

function setSecret(env: string, key: string, value: string) {
  const secrets = secretsForEnv(env);
  const idx = secrets.findIndex((s) => s.key === key);
  if (idx >= 0) {
    secrets[idx].value = value;
  } else {
    secrets.push({ key, value });
    secrets.sort((a, b) => a.key.localeCompare(b.key));
  }
}

export const mockBackend: Backend = {
  async GetAuthStatus(): Promise<AuthStatus> {
    return {
      authenticated: mockCurrentAccount !== "",
      username: mockCurrentAccount,
      accounts: [...mockAccounts],
      workspace_configured: true,
    };
  },

  async StartOAuthLogin(): Promise<OAuthStart> {
    mockSignIn = { session: `mock-sign-in-${++mockSignInCount}`, polls: 0 };
    return {
      session_id: mockSignIn.session,
      expires_at: new Date(Date.now() + 15 * 60 * 1000).toISOString(),
      // Nothing to enter anywhere: the preview completes the sign-in itself,
      // and its "open in browser" link points back at the preview.
      user_code: "PREVIEW",
      verification_uri: globalThis.location?.href ?? "",
    };
  },

  async GetOAuthLoginStatus(sessionID: string): Promise<OAuthStatus> {
    if (mockSignIn?.session !== sessionID) {
      throw createAppError("authentication_expired");
    }
    if (++mockSignIn.polls < 2) return { state: "pending" };
    mockSignIn = null;
    if (!mockAccounts.includes(mockSignInAccount)) mockAccounts.push(mockSignInAccount);
    mockCurrentAccount = mockSignInAccount;
    return { state: "success", username: mockSignInAccount };
  },

  async CancelOAuthLogin(sessionID: string): Promise<void> {
    if (mockSignIn?.session === sessionID) mockSignIn = null;
  },

  async Logout(login: string): Promise<void> {
    const gone = login || mockCurrentAccount;
    mockAccounts = mockAccounts.filter((account) => account !== gone);
    if (gone === mockCurrentAccount) mockCurrentAccount = mockAccounts.at(-1) ?? "";
  },

  async SwitchAccount(login: string): Promise<void> {
    if (!mockAccounts.includes(login)) throw createAppError("invalid_argument");
    mockCurrentAccount = login;
  },

  async GetRepoStatus(): Promise<RepoInfo> {
    const selected = mockRepoHistory.find((repo) => repo.path === mockSelectedRepoPath);
    return selected ? Object.assign({}, selected) : Object.assign({}, noRepo);
  },

  async BrowseRepository(): Promise<RepoInfo> {
    return mockBackend.GetRepoStatus();
  },

  async SelectRepository(path: string): Promise<RepoInfo> {
    mockSelectedRepoPath = path;
    return mockBackend.GetRepoStatus();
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
      username: previewUsername,
      environment: "development",
      workspace_id: "3f2b8c1e-9a4d-4e6b-8c2f-1a5d7e9b0c3d",
      control_genesis: "",
      key_created: true,
      mode: "initialize",
      has_secrets: false,
      can_decrypt: null,
      device_id: mockMembers[0].device_id,
      fingerprint: mockMembers[0].fingerprint,
      name: name || "you@laptop",
      pending: false,
      storage: storage || "oci://ghcr.io/enbu-net/enbu-enbu",
      founded: true,
    };
  },

  async SuggestStorage(): Promise<string> {
    return "oci://ghcr.io/enbu-net/enbu-enbu";
  },

  async GetWorkspace(repoPath: string): Promise<WorkspaceResponse> {
    const repo = mockRepoHistory.find((repo) => repo.path === mockSelectedRepoPath);
    if (!repo || repo.path !== repoPath) throw createAppError("conflict");
    const environment = currentEnvName();
    const conflicts = Object.hasOwn(mockConflictsByEnv, environment)
      ? mockConflictsByEnv[environment]
      : null;
    const secrets = conflicts ? [] : [...secretsForEnv(environment)];
    return {
      workspace_id: repo.workspace_id ?? "",
      environments: [...mockEnvs],
      hidden_environments: 0,
      secrets: { environment, secrets },
      conflicts,
    };
  },

  async ListEnvironments(): Promise<EnvInfo[]> {
    return [...mockEnvs];
  },

  async CreateEnvironment(name: string): Promise<void> {
    if (!validEnvironmentName(name)) throw createAppError("invalid_argument", { name });
    if (mockEnvs.some((e) => e.name.toLowerCase() === name.toLowerCase())) {
      throw createAppError("environment_already_exists", { name });
    }
    mockEnvs.push({ name, current: false });
    mockSecretsByEnv[name] = [];
  },

  async SwitchEnvironment(name: string): Promise<void> {
    mockEnvs = mockEnvs.map((e) => Object.assign({}, e, { current: e.name === name }));
  },

  async RenameEnvironment(name: string, newName: string): Promise<void> {
    if (!validEnvironmentName(newName)) throw createAppError("invalid_argument", { name: newName });
    // Names are unique ignoring case (app.RenameEnvironment).
    // A case-only change of the same environment is allowed.
    const taken = (e: EnvInfo) => e.name !== name && e.name.toLowerCase() === newName.toLowerCase();
    if (name === newName || mockEnvs.some(taken)) {
      throw createAppError("environment_already_exists", { name: newName });
    }
    mockEnvs = mockEnvs.map((e) => (e.name === name ? Object.assign({}, e, { name: newName }) : e));
    if (mockSecretsByEnv[name]) {
      mockSecretsByEnv[newName] = mockSecretsByEnv[name];
      delete mockSecretsByEnv[name];
    }
    if (mockFilesByEnv[name]) {
      mockFilesByEnv[newName] = mockFilesByEnv[name];
      delete mockFilesByEnv[name];
    }
  },

  async DeleteEnvironment(name: string, purge: boolean): Promise<EnvironmentDeletion> {
    if (currentEnvName() === name) throw createAppError("invalid_argument", { name });
    mockEnvs = mockEnvs.filter((e) => e.name !== name);
    delete mockSecretsByEnv[name];
    delete mockFilesByEnv[name];
    return purge
      ? { purged: mockHistoryByEnv[name]?.length ?? 0 }
      : { purged: 0, incarnation: "0b6f2c1e-6a4d-4c47-9d1e-3f2a7c5b8e90" };
  },

  async PurgeIncarnation(_incarnation: string): Promise<number> {
    return 1;
  },

  async ListSecrets(env: string): Promise<SecretsResponse> {
    const name = env || currentEnvName();
    const conflicted = mockConflictsByEnv[name]?.conflicts.map((c) => c.key) ?? [];
    if (conflicted.length > 0)
      throw createAppError("secret_conflict", { keys: conflicted.join(", ") });
    return { environment: name, secrets: [...secretsForEnv(name)] };
  },

  async AddSecret(
    repoPath: string,
    target: EnvironmentTarget,
    key: string,
    value: string,
  ): Promise<void> {
    checkShown(repoPath, target);
    setSecret(target.environment, key, value);
  },

  async EditSecret(
    repoPath: string,
    target: EnvironmentTarget,
    key: string,
    value: string,
  ): Promise<void> {
    checkShown(repoPath, target);
    const s = secretsForEnv(target.environment).find((s) => s.key === key);
    if (s) s.value = value;
  },

  async DeleteSecret(repoPath: string, target: EnvironmentTarget, key: string): Promise<void> {
    checkShown(repoPath, target);
    const name = target.environment;
    mockSecretsByEnv[name] = secretsForEnv(name).filter((s) => s.key !== key);
  },

  async PullSecrets(
    env: string,
    replace: boolean,
    confirm: string[],
    replaceFiles: string[],
  ): Promise<WrittenFile> {
    const written: string[] = [];
    const pending: string[] = [];
    const blocked: string[] = [];
    const removed: string[] = [];
    const name = env || currentEnvName();
    for (const file of filesForEnv(name)) {
      const take = replace || replaceFiles.includes(file.path);
      if (file.state === "new" && !confirm.includes(file.path)) pending.push(file.path);
      else if (
        (file.state === "changed" || file.state === "diverged" || file.state === "untracked") &&
        !take
      )
        blocked.push(file.path);
      else if (file.state === "removed") removed.push(file.path);
      else {
        if (file.state !== "synced") written.push(file.path);
        file.state = "synced";
      }
    }
    mockFilesByEnv[name] = filesForEnv(name).filter((file) => file.state !== "removed");
    return {
      output: ".env",
      count: secretsForEnv(name).length,
      files: { written, pending, blocked, removed },
    };
  },

  async FileStatus(env: string): Promise<FilesStatus> {
    const name = env || currentEnvName();
    return {
      environment: name,
      output: ".env",
      files: filesForEnv(name).map((file) => ({ path: file.path, state: file.state })),
    };
  },

  async AddFile(
    repoPath: string,
    target: EnvironmentTarget,
    path: string,
    content: string,
  ): Promise<void> {
    checkShown(repoPath, target);
    if (!path || path.startsWith("/") || path.split("/").includes("..")) {
      throw createAppError("file_path_invalid", { path });
    }
    if ((content.length * 3) / 4 > 64 * 1024) {
      throw createAppError("file_too_large", { path, limit: "64 KiB", total: "1 MiB" });
    }
    const files = filesForEnv(target.environment).filter((file) => file.path !== path);
    files.push({ path, state: "synced" });
    mockFilesByEnv[target.environment] = files.sort((a, b) => a.path.localeCompare(b.path));
  },

  async PushFiles(
    repoPath: string,
    target: EnvironmentTarget,
    paths: string[],
    _force: boolean,
  ): Promise<PushResult> {
    checkShown(repoPath, target);
    const result: PushResult = { pushed: [], merged: [], unmerged: [], updated: false };
    for (const file of filesForEnv(target.environment)) {
      const send =
        paths.length > 0
          ? paths.includes(file.path)
          : file.state === "changed" || file.state === "diverged";
      if (!send) continue;
      result.pushed.push(file.path);
      if (file.state === "diverged") result.merged.push(file.path);
      file.state = "synced";
    }
    return result;
  },

  async RemoveFiles(repoPath: string, target: EnvironmentTarget, paths: string[]): Promise<void> {
    checkShown(repoPath, target);
    const missing = paths.find(
      (p) => !filesForEnv(target.environment).some((file) => file.path === p),
    );
    if (missing) throw createAppError("file_not_found", { path: missing });
    mockFilesByEnv[target.environment] = filesForEnv(target.environment).filter(
      (file) => !paths.includes(file.path),
    );
  },

  async ListConflicts(env: string): Promise<ConflictSet> {
    const name = env || currentEnvName();
    return mockConflictsByEnv[name] ?? { environment: name, id: "", heads: [], conflicts: [] };
  },
  async ResolveConflicts(env: string, heads: string[], choices: SecretChoice[]): Promise<void> {
    const name = env || currentEnvName();
    const set = mockConflictsByEnv[name];
    if (!set || set.heads.join() !== heads.join()) throw createAppError("conflict");
    if (set.conflicts.some((c) => !choices.some((choice) => choice.key === c.key))) {
      throw createAppError("secret_conflict", { keys: set.conflicts.map((c) => c.key).join(", ") });
    }
    const secrets = secretsForEnv(name).filter((s) => !choices.some((c) => c.key === s.key));
    for (const choice of choices) {
      if (!choice.delete) secrets.push({ key: choice.key, value: choice.value });
    }
    mockSecretsByEnv[name] = secrets.sort((a, b) => a.key.localeCompare(b.key));
    const { [name]: _resolved, ...rest } = mockConflictsByEnv;
    mockConflictsByEnv = rest;
  },
  async ListHistory(env: string): Promise<HistoryEntry[]> {
    return (mockHistoryByEnv[env || currentEnvName()] ?? []).map((entry, i) => ({
      index: i + 1,
      timestamp: entry.timestamp,
      tag: `mock-revision-${i + 1}`,
    }));
  },
  async ExposedValues(_env: string): Promise<ExposedValue[]> {
    return [];
  },
  async DiffHistory(env: string, from: number, to: number): Promise<Diff> {
    const history = mockHistoryByEnv[env || currentEnvName()] ?? [];
    const at = (index: number) => {
      const entry = history[index - 1];
      if (!entry) throw createAppError("invalid_argument", { index: String(index) });
      return entry.secrets;
    };
    return diffSecrets(at(from), at(to));
  },
  async ReviewRemovedRevision(): Promise<RemovalReview> {
    throw createAppError("conflict");
  },
  async RestoreHistory(repoPath: string, target: EnvironmentTarget, tag: string): Promise<void> {
    checkShown(repoPath, target);
    const name = target.environment;
    const history = mockHistoryByEnv[name] ?? [];
    const entry = history.find((_, index) => `mock-revision-${index + 1}` === tag);
    if (!entry) throw createAppError("conflict");
    history.push({ timestamp: new Date().toISOString(), secrets: { ...entry.secrets } });
    mockSecretsByEnv[name] = Object.entries(entry.secrets)
      .map(([key, value]) => ({ key, value }))
      .sort((a, b) => a.key.localeCompare(b.key));
  },
  async ListRepositories(): Promise<RepoInfo[]> {
    return [...mockRepoHistory];
  },
  async RemoveRepository(path: string): Promise<void> {
    const idx = mockRepoHistory.findIndex((r) => r.path === path);
    if (idx >= 0) mockRepoHistory.splice(idx, 1);
    if (mockSelectedRepoPath === path) mockSelectedRepoPath = "";
  },
  async ListMembers(): Promise<MemberInfo[]> {
    return [...mockMembers];
  },
  async ListJoinRequests(): Promise<JoinRequestInfo[]> {
    return [...mockJoinRequests];
  },
  async ApproveMember(deviceID: string, name: string): Promise<void> {
    const request = mockJoinRequests.find((r) => r.device_id === deviceID);
    if (!request) throw createAppError("invalid_argument");
    mockJoinRequests = mockJoinRequests.filter((r) => r.device_id !== deviceID);
    mockMembers = [
      ...mockMembers,
      {
        device_id: request.device_id,
        fingerprint: request.fingerprint,
        name: name || request.name,
        recipient: request.recipient,
        algorithm: request.algorithm,
        manages_members: false,
        roles: [{ role: "member" }],
        self: false,
      },
    ];
  },
  async RemoveMember(deviceID: string): Promise<void> {
    if (!mockMembers.some((m) => m.device_id === deviceID))
      throw createAppError("invalid_argument");
    mockMembers = mockMembers.filter((m) => m.device_id !== deviceID);
  },
  async ListRoles(): Promise<RoleInfo[]> {
    return [
      {
        name: "admin",
        scope: "workspace",
        title: { en: "Admin", ja: "管理者" },
        description: { en: "Approves and removes devices, gives roles and changes the policy." },
      },
      { name: "editor", scope: "env", title: { en: "Editor" }, description: {} },
      {
        name: "member",
        scope: "workspace",
        title: { en: "Member", ja: "メンバー" },
        description: {},
      },
      { name: "viewer", scope: "env", title: { en: "Viewer" }, description: {} },
    ];
  },
  async SetRole(deviceID: string, role: string, env: string, on: boolean): Promise<void> {
    if (!mockMembers.some((m) => m.device_id === deviceID))
      throw createAppError("invalid_argument");
    const resource = env ? `secrets/${env}` : "";
    mockMembers = mockMembers.map((m) => {
      if (m.device_id !== deviceID) return m;
      const roles = m.roles.filter((r) => !(r.role === role && (r.env ?? "") === resource));
      if (on) roles.push(resource ? { role, env: resource } : { role });
      return Object.assign({}, m, {
        roles,
        manages_members: roles.some((r) => r.role === "admin" && !r.env),
      });
    });
  },
  async RestrictEnvironment(name: string, restricted: boolean): Promise<void> {
    if (!mockEnvs.some((e) => e.name === name))
      throw createAppError("environment_not_found", { name });
    mockEnvs = mockEnvs.map((e) => (e.name === name ? Object.assign({}, e, { restricted }) : e));
    if (restricted) await mockBackend.SetRole(mockMembers[0].device_id, "editor", name, true);
  },
  async GetIdentity(): Promise<PublicInfo> {
    const self = mockMembers[0];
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
    const repo = mockRepoHistory.find((entry) => entry.path === mockSelectedRepoPath);
    if (repo) repo.storage = storage;
  },
  async GetAppVersion(): Promise<string> {
    return "";
  },
  // The preview is not a release; it has nothing to update.
  async CheckForUpdate(): Promise<UpdateStatus> {
    return { method: "development" as UpdateMethod, current: "", available: false };
  },
  async InstallUpdate(): Promise<UpdateStatus> {
    throw createAppError("invalid_argument");
  },
  async RestartApp(): Promise<void> {
    throw createAppError("invalid_argument");
  },
};
