// The data the desktop backend exchanges with the UI. The types come from the
// Go structs through the generated bindings, so a field changed in Go is a
// type error here.
export type {
  AuthStatus,
  IdentityDiagnosis,
  OAuthStart,
  OAuthStatus,
  RepoInfo,
  VariableItem,
  VariablesResponse,
  WorkspaceResponse,
} from "../bindings/github.com/enbu-net/enbu/desktop/models";
export type {
  ArtifactBranch,
  ArtifactJoinRequest,
  ArtifactRecoveryPreview,
  ArtifactRow,
  ConflictSet,
  Diff,
  RemovalReview,
  RoleChange,
  RoleInfo,
  SetAsideRevision,
  EnvInfo,
  EnvironmentDeletion,
  ExposedDevice,
  ExposedValue,
  HistoryEntry,
  FileState,
  FilesStatus,
  PushResult,
  EnvironmentTarget,
  ControlUsage,
  InitResult,
  JoinRequestInfo,
  RefoundResult,
  MemberInfo,
  ProgressStep,
  ConflictChoice,
  KeyConflict,
  Warning,
  WrittenFile,
} from "../bindings/github.com/enbu-net/enbu/app/models";
export {
  Operation,
  Step,
  StepStatus,
  WarningCode,
} from "../bindings/github.com/enbu-net/enbu/app/models";
export type { PublicInfo } from "../bindings/github.com/enbu-net/enbu/pkg/identity/models";
export { Method as UpdateMethod } from "../bindings/github.com/enbu-net/enbu/pkg/selfupdate/models";
export { InitMode } from "../bindings/github.com/enbu-net/enbu/app/models";
export { FileState as FileCondition } from "../bindings/github.com/enbu-net/enbu/pkg/protocol/models";
export { OAuthState } from "../bindings/github.com/enbu-net/enbu/desktop/models";
export type { Status as UpdateStatus } from "../bindings/github.com/enbu-net/enbu/pkg/selfupdate/models";

import type { RepoInfo } from "../bindings/github.com/enbu-net/enbu/desktop/models";

/** What the backend reports when no repository is selected: no path. */
export const noRepo: RepoInfo = {
  initialized: false,
  has_remote: false,
  storage_configured: false,
};
