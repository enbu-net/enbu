// The preview backend: the workspace, its environments and their secrets.
import type {
  EnvInfo,
  EnvironmentDeletion,
  FilesStatus,
  EnvironmentTarget,
  VariablesResponse,
  WorkspaceResponse,
  WrittenFile,
} from "./types";
import { FileCondition } from "./types";
import { createAppError } from "./app-error";
import type { Backend } from "./backend";
import {
  validEnvironmentName,
  filesForEnv,
  mockHistoryByEnv,
  mockRepoHistory,
  currentEnvName,
  secretsForEnv,
  checkShown,
  setSecret,
  mock,
  mockOutput,
  variablesFor,
  variableFilesFor,
} from "./mock-state";

export const secretMethods = {
  async GetWorkspace(repoPath: string): Promise<WorkspaceResponse> {
    const repo = mockRepoHistory.find((r) => r.path === mock.selectedRepoPath);
    if (!repo || repo.path !== repoPath) throw createAppError("conflict");
    const environment = currentEnvName();
    const conflicts = Object.hasOwn(mock.conflictsByEnv, environment)
      ? mock.conflictsByEnv[environment]
      : null;
    const files = conflicts ? [] : variableFilesFor(environment);
    return {
      workspace_id: repo.workspace_id ?? "",
      environments: [...mock.envs],
      hidden_environments: 0,
      variables: { environment, output: mockOutput, files },
      conflicts: conflicts ?? null,
    };
  },

  async ListEnvironments(): Promise<EnvInfo[]> {
    return [...mock.envs];
  },

  async CreateEnvironment(name: string): Promise<void> {
    if (!validEnvironmentName(name)) throw createAppError("invalid_argument", { name });
    if (mock.envs.some((e) => e.name.toLowerCase() === name.toLowerCase())) {
      throw createAppError("environment_already_exists", { name });
    }
    mock.envs.push({ name, current: false });
    mock.secretsByEnv[name] = [];
  },

  async SwitchEnvironment(name: string): Promise<void> {
    mock.envs = mock.envs.map((e) => Object.assign({}, e, { current: e.name === name }));
  },

  async RenameEnvironment(name: string, newName: string): Promise<void> {
    if (!validEnvironmentName(newName)) throw createAppError("invalid_argument", { name: newName });
    // Names are unique ignoring case (app.RenameEnvironment).
    // A case-only change of the same environment is allowed.
    const taken = (e: EnvInfo) => e.name !== name && e.name.toLowerCase() === newName.toLowerCase();
    if (name === newName || mock.envs.some(taken)) {
      throw createAppError("environment_already_exists", { name: newName });
    }
    mock.envs = mock.envs.map((e) =>
      e.name === name ? Object.assign({}, e, { name: newName }) : e,
    );
    if (mock.secretsByEnv[name]) {
      mock.secretsByEnv[newName] = mock.secretsByEnv[name];
      delete mock.secretsByEnv[name];
    }
    if (mock.otherVariablesByEnv[name]) {
      mock.otherVariablesByEnv[newName] = mock.otherVariablesByEnv[name];
      delete mock.otherVariablesByEnv[name];
    }
    if (mock.filesByEnv[name]) {
      mock.filesByEnv[newName] = mock.filesByEnv[name];
      delete mock.filesByEnv[name];
    }
  },

  async DeleteEnvironment(name: string, purge: boolean): Promise<EnvironmentDeletion> {
    if (currentEnvName() === name) throw createAppError("invalid_argument", { name });
    mock.envs = mock.envs.filter((e) => e.name !== name);
    delete mock.secretsByEnv[name];
    delete mock.otherVariablesByEnv[name];
    delete mock.filesByEnv[name];
    return purge
      ? { purged: mockHistoryByEnv[name]?.length ?? 0 }
      : { purged: 0, incarnation: "0b6f2c1e-6a4d-4c47-9d1e-3f2a7c5b8e90" };
  },

  async PurgeIncarnation(_incarnation: string): Promise<number> {
    return 1;
  },

  async ListVariables(env: string, path: string): Promise<VariablesResponse> {
    const name = env || currentEnvName();
    const conflicted = mock.conflictsByEnv[name]?.conflicts.map((c) => c.key) ?? [];
    if (conflicted.length > 0)
      throw createAppError("edit_conflict", { keys: conflicted.join("\n") });
    const file = path || mockOutput;
    return {
      environment: name,
      output: mockOutput,
      files: [{ path: file, variables: [...variablesFor(name, file)] }],
    };
  },

  async AddVariable(
    repoPath: string,
    target: EnvironmentTarget,
    path: string,
    key: string,
    value: string,
  ): Promise<void> {
    checkShown(repoPath, target);
    if (variablesFor(target.environment, path).some((s) => s.key === key))
      throw createAppError("variable_already_exists", { key });
    setSecret(target.environment, key, value, path);
  },

  async EditVariable(
    repoPath: string,
    target: EnvironmentTarget,
    path: string,
    key: string,
    value: string,
  ): Promise<void> {
    checkShown(repoPath, target);
    const variable = variablesFor(target.environment, path).find((s) => s.key === key);
    if (!variable) throw createAppError("variable_not_found", { key });
    variable.value = value;
  },

  async DeleteVariable(
    repoPath: string,
    target: EnvironmentTarget,
    path: string,
    key: string,
  ): Promise<void> {
    checkShown(repoPath, target);
    const variables = variablesFor(target.environment, path);
    const index = variables.findIndex((s) => s.key === key);
    if (index >= 0) variables.splice(index, 1);
  },

  async PullFiles(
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
      if (file.state === FileCondition.FileNew && !confirm.includes(file.path))
        pending.push(file.path);
      else if (
        (file.state === FileCondition.FileChanged ||
          file.state === FileCondition.FileDiverged ||
          file.state === FileCondition.FileUntracked) &&
        !take
      )
        blocked.push(file.path);
      else if (file.state === FileCondition.FileRemoved) removed.push(file.path);
      else {
        if (file.state !== FileCondition.FileSynced) written.push(file.path);
        file.state = FileCondition.FileSynced;
        file.pushable = false;
      }
    }
    mock.filesByEnv[name] = filesForEnv(name).filter(
      (file) => file.state !== FileCondition.FileRemoved,
    );
    return {
      output: ".env",
      count: secretsForEnv(name).length,
      files: { written, pending, blocked, removed, warnings: [] },
    };
  },

  async FileStatus(env: string): Promise<FilesStatus> {
    const name = env || currentEnvName();
    return {
      environment: name,
      output: ".env",
      files: filesForEnv(name).map((file) => ({
        path: file.path,
        state: file.state,
        pushable: file.pushable,
      })),
      set_aside: [],
    };
  },
} satisfies Partial<Backend>;
