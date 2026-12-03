// The preview backend's data and the helpers its methods share.
import {
  FileCondition,
  type ConflictSet,
  type Diff,
  type EnvInfo,
  type FileState,
  type EnvironmentTarget,
  type JoinRequestInfo,
  type MemberInfo,
  type RepoInfo,
} from "./types";
import { createAppError } from "./app-error";

export const previewUsername = "yashikota";

/** The names the real backend accepts (config.ValidEnvironmentName). */
export function validEnvironmentName(name: string): boolean {
  return name.length <= 100 && /^[A-Za-z0-9_.-]+$/.test(name) && !name.endsWith(".");
}

// The files of each environment and how the preview's folder compares with
// them: development shows a change to push and one to pull.

export function filesForEnv(env: string): FileState[] {
  return (mock.filesByEnv[env || currentEnvName()] ??= []);
}

// Staging shows what two people editing one secret at the same time looks like.

// Each environment's past contents, oldest first; the last is the current one.
export const mockHistoryByEnv: Record<
  string,
  { timestamp: string; secrets: Record<string, string> }[]
> = {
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

function sortedKeys(record: Record<string, string>): string[] {
  return Object.keys(record).toSorted();
}

export function diffSecrets(from: Record<string, string>, to: Record<string, string>): Diff {
  return {
    added: sortedKeys(to).filter((key) => !(key in from)),
    removed: sortedKeys(from).filter((key) => !(key in to)),
    modified: sortedKeys(to).filter((key) => key in from && from[key] !== to[key]),
  };
}

export const mockRepoHistory: RepoInfo[] = [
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

export function currentEnvName(): string {
  return mock.envs.find((e) => e.current)?.name ?? "development";
}

export function secretsForEnv(env: string): { key: string; value: string }[] {
  const name = env || currentEnvName();
  return (mock.secretsByEnv[name] ??= []);
}

/** The environment's .env file in the preview. */
export const mockOutput = ".env";

/** The variables of the key-value file at path: the .env file's are secretsForEnv's. */
export function variablesFor(env: string, path: string): { key: string; value: string }[] {
  if (path === mockOutput) return secretsForEnv(env);
  const files = (mock.otherVariablesByEnv[env || currentEnvName()] ??= {});
  return (files[path] ??= []);
}

/** The key-value files of env with at least one variable, sorted by path. */
export function variableFilesFor(
  env: string,
): { path: string; variables: { key: string; value: string }[] }[] {
  const name = env || currentEnvName();
  const paths = [mockOutput, ...Object.keys(mock.otherVariablesByEnv[name] ?? {})];
  return paths
    .map((path) => ({ path, variables: [...variablesFor(name, path)] }))
    .filter((file) => file.variables.length > 0)
    .toSorted((a, b) => a.path.localeCompare(b.path));
}

// Two signed-in accounts, so the preview shows switching and signing out.
// A sign-in the preview pretends to complete after two polls, adding this account.
export const mockSignInAccount = "mona";

/** Rejects a change made on the screen of another repository or environment, as desktop.Service does. */
export function checkShown(repoPath: string, target: EnvironmentTarget) {
  const repo = mockRepoHistory.find((entry) => entry.path === mock.selectedRepoPath);
  const env = mock.envs.find((entry) => entry.name === target.environment);
  if (
    repo?.path !== repoPath ||
    repo.workspace_id !== target.workspace_id ||
    !env ||
    (env.incarnation ?? "") !== target.incarnation
  ) {
    throw createAppError("conflict");
  }
}

/** This device: the first member of the preview workspace. */
export function selfMember(): MemberInfo {
  const self = mock.members[0];
  if (!self) throw new Error("the preview workspace has no members");
  return self;
}

export function setSecret(env: string, key: string, value: string, path: string = mockOutput) {
  const secrets = variablesFor(env, path);
  const existing = secrets.find((s) => s.key === key);
  if (existing) {
    existing.value = value;
  } else {
    secrets.push({ key, value });
    secrets.sort((a, b) => a.key.localeCompare(b.key));
  }
}

interface MockState {
  envs: EnvInfo[];
  secretsByEnv: Record<string, { key: string; value: string }[]>;
  /** Key-value files other than the .env file, by environment and path. */
  otherVariablesByEnv: Record<string, Record<string, { key: string; value: string }[]>>;
  filesByEnv: Record<string, FileState[]>;
  conflictsByEnv: Record<string, ConflictSet>;
  members: MemberInfo[];
  joinRequests: JoinRequestInfo[];
  selectedRepoPath: string;
  accounts: string[];
  currentAccount: string;
  signIn: { session: string; polls: number } | null;
  signInCount: number;
}

/** What the preview remembers between calls; every method reads and changes it. */
export const mock: MockState = {
  envs: [
    { name: "development", current: true },
    { name: "production", current: false },
    { name: "staging", current: false },
  ],
  secretsByEnv: {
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
  },
  otherVariablesByEnv: {
    development: {
      "config/app.env": [
        { key: "LOG_LEVEL", value: "debug" },
        { key: "PORT", value: "8080" },
      ],
    },
  },
  filesByEnv: {
    development: [
      { path: ".env", state: FileCondition.FileSynced, pushable: false },
      { path: "certs/dev.pem", state: FileCondition.FileChanged, pushable: true },
      { path: "config/app.json", state: FileCondition.FileOutdated, pushable: false },
    ],
    production: [{ path: ".env", state: FileCondition.FileSynced, pushable: false }],
    staging: [{ path: ".env", state: FileCondition.FileSynced, pushable: false }],
  },
  conflictsByEnv: {
    staging: {
      environment: "staging",
      id: "mock-conflict",
      heads: ["mock-head-a", "mock-head-b"],
      conflicts: [
        {
          key: "API_KEY",
          path: ".env.staging",
          name: "API_KEY",
          candidates: [
            { value: "sk-stg-abc123", deleted: false },
            { value: "sk-stg-rotated", deleted: false },
          ],
        },
      ],
    },
  },
  members: [
    {
      device_id: "aabbccdd".repeat(8),
      fingerprint: "aabb-ccdd-aabb-ccdd-aabb-ccdd-aabb-ccdd",
      name: "you@laptop",
      recipient: "age1pq1demo-self",
      algorithm: "p256",
      manages_members: true,
      roles: [{ role: "admin" }, { role: "member" }],
      self: true,
    },
    {
      device_id: "11223344".repeat(8),
      fingerprint: "1122-3344-1122-3344-1122-3344-1122-3344",
      name: "sato@desktop",
      recipient: "age1pq1demo-peer",
      algorithm: "ed25519",
      manages_members: false,
      roles: [{ role: "member" }],
      self: false,
    },
  ],
  joinRequests: [
    {
      device_id: "55667788".repeat(8),
      fingerprint: "5566-7788-5566-7788-5566-7788-5566-7788",
      name: "suzuki@MacBook-Air",
      recipient: "age1pq1demo-request",
      algorithm: "p256",
      requested_at: "2026-10-06T09:30:00Z",
    },
  ],
  selectedRepoPath: mockRepoHistory[0]?.path ?? "",
  accounts: ["octocat", previewUsername],
  currentAccount: previewUsername,
  signIn: null,
  signInCount: 0,
};
