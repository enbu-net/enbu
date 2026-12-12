import type { Backend } from "./backend";
import { accountMethods } from "./mock-backend-account";
import { fileMethods } from "./mock-backend-files";
import { secretMethods } from "./mock-backend-secrets";

export { validEnvironmentName } from "./mock-state";

/** The browser preview's backend: an in-memory workspace that behaves like desktop.Service. */
export const mockBackend: Backend = {
  ...accountMethods,
  ...secretMethods,
  ...fileMethods,
  async InitArtifact() {},
  async EnrollArtifact() {
    return { device: "preview", request: "preview" };
  },
  async AdmitArtifact() {},
  async GetArtifacts() {
    return { files: [], outbox: 0, pending: 0, recovery: [] };
  },
  async PushArtifacts() {},
  async PullArtifact() {},
  async RemoveArtifact() {},
  async TrackArtifact() {},
  async PreviewArtifactRecovery(_path, _selection, commit) {
    return { commit, changes: [] };
  },
  async RecoverArtifact() {},
  async ResolveArtifactCandidate() {},
  async ResolveArtifactControl() {},
};
