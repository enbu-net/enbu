// The preview backend: files, conflicts, history and members.
import type {
  ConflictSet,
  Diff,
  RemovalReview,
  ExposedValue,
  HistoryEntry,
  PushResult,
  EnvironmentTarget,
  JoinRequestInfo,
  MemberInfo,
  RoleChange,
  RoleInfo,
  ConflictChoice,
} from "./types";
import { FileCondition } from "./types";
import { createAppError } from "./app-error";
import type { Backend } from "./backend";
import {
  filesForEnv,
  mockHistoryByEnv,
  diffSecrets,
  currentEnvName,
  secretsForEnv,
  checkShown,
  mock,
  selfMember,
} from "./mock-state";

export const fileMethods = {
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
    files.push({ path, state: FileCondition.FileSynced, pushable: false });
    mock.filesByEnv[target.environment] = files.toSorted((a, b) => a.path.localeCompare(b.path));
  },

  async PushFiles(
    repoPath: string,
    target: EnvironmentTarget,
    paths: string[],
    _force: boolean,
  ): Promise<PushResult> {
    checkShown(repoPath, target);
    const result: PushResult = {
      pushed: [],
      merged: [],
      unmerged: [],
      updated: false,
      warnings: [],
    };
    for (const file of filesForEnv(target.environment)) {
      const send = paths.length > 0 ? paths.includes(file.path) : file.pushable;
      if (!send) continue;
      result.pushed.push(file.path);
      if (file.state === FileCondition.FileDiverged) result.merged.push(file.path);
      file.state = FileCondition.FileSynced;
      file.pushable = false;
    }
    return result;
  },

  async RemoveFiles(repoPath: string, target: EnvironmentTarget, paths: string[]): Promise<void> {
    checkShown(repoPath, target);
    const missing = paths.find(
      (p) => !filesForEnv(target.environment).some((file) => file.path === p),
    );
    if (missing) throw createAppError("file_not_found", { path: missing });
    mock.filesByEnv[target.environment] = filesForEnv(target.environment).filter(
      (file) => !paths.includes(file.path),
    );
  },

  async ListConflicts(env: string): Promise<ConflictSet> {
    const name = env || currentEnvName();
    return mock.conflictsByEnv[name] ?? { environment: name, id: "", heads: [], conflicts: [] };
  },
  async ResolveConflicts(env: string, heads: string[], choices: ConflictChoice[]): Promise<void> {
    const name = env || currentEnvName();
    const set = mock.conflictsByEnv[name];
    if (!set || set.heads.join() !== heads.join()) throw createAppError("conflict");
    if (set.conflicts.some((c) => !choices.some((choice) => choice.key === c.key))) {
      throw createAppError("edit_conflict", { keys: set.conflicts.map((c) => c.key).join("\n") });
    }
    const secrets = secretsForEnv(name).filter((s) => !choices.some((c) => c.key === s.key));
    for (const choice of choices) {
      if (!choice.delete) secrets.push({ key: choice.key, value: choice.value });
    }
    mock.secretsByEnv[name] = secrets.toSorted((a, b) => a.key.localeCompare(b.key));
    const { [name]: _resolved, ...rest } = mock.conflictsByEnv;
    mock.conflictsByEnv = rest;
  },
  async ListHistory(env: string): Promise<HistoryEntry[]> {
    return (mockHistoryByEnv[env || currentEnvName()] ?? []).map((entry, i) => ({
      index: i + 1,
      timestamp: entry.timestamp,
      tag: `mock-revision-${i + 1}`,
      author: "alice@laptop",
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
    mock.secretsByEnv[name] = Object.entries(entry.secrets)
      .map(([key, value]) => ({ key, value }))
      .toSorted((a, b) => a.key.localeCompare(b.key));
  },
  async ListMembers(): Promise<MemberInfo[]> {
    return [...mock.members];
  },
  async ListJoinRequests(): Promise<JoinRequestInfo[]> {
    return [...mock.joinRequests];
  },
  async ApproveMember(deviceID: string, name: string): Promise<void> {
    const request = mock.joinRequests.find((r) => r.device_id === deviceID);
    if (!request) throw createAppError("invalid_argument");
    mock.joinRequests = mock.joinRequests.filter((r) => r.device_id !== deviceID);
    mock.members = [
      ...mock.members,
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
  async RejectJoinRequest(deviceID: string): Promise<number> {
    const before = mock.joinRequests.length;
    mock.joinRequests = mock.joinRequests.filter((r) => r.device_id !== deviceID);
    if (mock.joinRequests.length === before) throw createAppError("invalid_argument");
    return before - mock.joinRequests.length;
  },
  async DeleteOldJoinRequests(days: number): Promise<number> {
    const oldest = Date.now() - (days > 0 ? days : 30) * 24 * 60 * 60 * 1000;
    const before = mock.joinRequests.length;
    mock.joinRequests = mock.joinRequests.filter((r) => Date.parse(r.requested_at) >= oldest);
    return before - mock.joinRequests.length;
  },
  async RemoveMember(deviceID: string): Promise<void> {
    if (!mock.members.some((m) => m.device_id === deviceID))
      throw createAppError("invalid_argument");
    mock.members = mock.members.filter((m) => m.device_id !== deviceID);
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
  async SetRoles(deviceID: string, env: string, changes: RoleChange[]): Promise<void> {
    if (!mock.members.some((m) => m.device_id === deviceID) || changes.length === 0)
      throw createAppError("invalid_argument");
    const resource = env ? `secrets/${env}` : "";
    mock.members = mock.members.map((m) => {
      if (m.device_id !== deviceID) return m;
      let roles = m.roles;
      for (const { role, on } of changes) {
        roles = roles.filter((r) => !(r.role === role && (r.env ?? "") === resource));
        if (on) roles.push(resource ? { role, env: resource } : { role });
      }
      return Object.assign({}, m, {
        roles,
        manages_members: roles.some((r) => r.role === "admin" && !r.env),
      });
    });
  },
  async RestrictEnvironment(name: string, restricted: boolean): Promise<void> {
    if (!mock.envs.some((e) => e.name === name))
      throw createAppError("environment_not_found", { name });
    mock.envs = mock.envs.map((e) => (e.name === name ? Object.assign({}, e, { restricted }) : e));
    if (restricted)
      await fileMethods.SetRoles(selfMember().device_id, name, [{ role: "editor", on: true }]);
  },
} satisfies Partial<Backend>;
