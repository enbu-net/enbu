// The data the desktop backend exchanges with the UI. The types come from the
// Go structs through the generated bindings, so a field changed in Go is a
// type error here.
export type {
  AuthStatus,
  IdentityDiagnosis,
  OAuthStart,
  OAuthStatus,
  RepoInfo,
  SetupStatus,
} from "../bindings/github.com/enbu-net/enbu/desktop/models";
export type {
  ArtifactBranch,
  ArtifactEnrollmentDetails,
  ArtifactJoinRequest,
  ArtifactRecoveryPreview,
  ArtifactRow,
  DotenvEntry,
  DotenvSaveResult,
  DotenvSnapshot,
} from "../bindings/github.com/enbu-net/enbu/app/models";
export type { PublicInfo } from "../bindings/github.com/enbu-net/enbu/pkg/identity/models";
export { Method as UpdateMethod } from "../bindings/github.com/enbu-net/enbu/pkg/selfupdate/models";
export { OAuthState } from "../bindings/github.com/enbu-net/enbu/desktop/models";
export type { Status as UpdateStatus } from "../bindings/github.com/enbu-net/enbu/pkg/selfupdate/models";

import type { RepoInfo } from "../bindings/github.com/enbu-net/enbu/desktop/models";

/** What the backend reports when no repository is selected: no path. */
export const noRepo: RepoInfo = {
  has_remote: false,
};
