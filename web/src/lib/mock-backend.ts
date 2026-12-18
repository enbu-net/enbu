import type { Backend } from "./backend";
import type { ArtifactRow, DotenvSnapshot } from "./types";
import { createAppError } from "./app-error";
import { accountMethods } from "./mock-backend-account";
import { mock, mockRepoHistory } from "./mock-state";

const example = "config.json";
const metadata = {
  name: example,
  mode: "opaque",
  mediaType: "application/json",
  tags: [],
  annotations: {},
};
const files = new Map<string, ArtifactRow[]>([
  [
    "preview",
    [
      {
        id: "config",
        path: example,
        state: "unchanged",
        versions: 2,
        base: ["release"],
        candidates: [
          { commit: "release", metadata, size: 2048 },
          { commit: "local", metadata, size: 2456 },
        ],
      },
      {
        id: "cert",
        path: "certificate.pem",
        state: "remote",
        versions: 1,
        candidates: [
          {
            commit: "certificate",
            metadata: { ...metadata, name: "certificate.pem", mediaType: "application/x-pem-file" },
            size: 1234,
          },
        ],
      },
    ],
  ],
]);
function selected(path: string, selection: string) {
  const rows = files.get(selection);
  if (
    !rows ||
    mock.selectedRepoPath !== path ||
    !mockRepoHistory.some((repo) => repo.path === path && repo.artifact === selection)
  )
    throw createAppError("conflict");
  return rows;
}
function find(path: string, selection: string, item: string) {
  const row = selected(path, selection).find((file) => file.id === item);
  if (!row) throw createAppError("conflict");
  return row;
}
let sequence = 0;
const dotenv = new Map<string, DotenvSnapshot>();

export const mockBackend: Backend = {
  ...accountMethods,
  async InitArtifact(path, storage) {
    const repo = mockRepoHistory.find((item) => item.path === path);
    if (!repo || repo.artifact || path !== mock.selectedRepoPath) throw createAppError("conflict");
    repo.artifact = "preview-" + String(++sequence);
    repo.storage = storage;
    files.set(repo.artifact, []);
  },
  async GetArtifacts(path, selection) {
    return {
      files: structuredClone(selected(path, selection)),
      outbox: 0,
      pending: 0,
      recovery: [],
    };
  },
  async GetArtifactHistory(path, selection, id) {
    const row = selected(path, selection).find((file) => file.id === id);
    return {
      id,
      pending: 0,
      versions:
        row?.candidates.map((c) =>
          c.metadata
            ? {
                commit: c.commit,
                name: c.metadata.name,
                export: "current",
                deleted: false,
                current: true,
              }
            : { commit: c.commit, deleted: true, current: true },
        ) ?? [],
    };
  },
  async TrackArtifact(path, selection, file) {
    const rows = selected(path, selection);
    if (rows.some((row) => row.path === file)) throw createAppError("conflict");
    rows.push({ id: String(++sequence), path: file, state: "added", versions: 0, candidates: [] });
  },

  async TrackDotenvArtifact(path, selection, file) {
    await mockBackend.TrackArtifact(path, selection, file);
    const row = selected(path, selection).find((entry) => entry.path === file);
    if (!row) throw createAppError("conflict");
    row.mode = "dotenv";
    dotenv.set(row.id, { revision: "preview-" + String(++sequence), entries: [] });
  },
  async ReadArtifactDotenv(path, selection, item, file) {
    const row = find(path, selection, item);
    const document = dotenv.get(item);
    if (row.path !== file || !document) throw createAppError("conflict");
    return structuredClone(document);
  },
  async SetDotenvEditorOpen() {},
  async SaveArtifactDotenv(path, selection, item, file, revision) {
    const current = await mockBackend.ReadArtifactDotenv(path, selection, item, file);
    if (current.revision !== revision) throw createAppError("dotenv_changed");
    return { path: ".enbu-dotenv-preview" };
  },
  async PushArtifacts(path, selection) {
    for (const row of selected(path, selection)) {
      if (row.state !== "added") continue;
      const commit = String(++sequence);
      row.state = "unchanged";
      row.versions = 1;
      row.base = [commit];
      row.candidates = [
        {
          commit,
          metadata: { ...metadata, name: row.path, mode: row.mode ?? metadata.mode },
          size: 0,
        },
      ];
    }
  },
  async PullArtifact(path, selection, item, file) {
    const row = find(path, selection, item);
    if (row.candidates.length !== 1) throw createAppError("conflict");
    row.path = file;
    row.state = "unchanged";
    row.base = row.candidates.map((candidate) => candidate.commit);
  },
  async RemoveArtifact(path, selection, item, file, base) {
    const row = find(path, selection, item);
    if (row.path !== file || JSON.stringify(row.base ?? []) !== JSON.stringify(base))
      throw createAppError("conflict");
    files.set(
      selection,
      selected(path, selection).filter((candidate) => candidate.id !== item),
    );
  },
  async ResolveArtifactCandidate(path, selection, item, chosen, reviewed) {
    const row = find(path, selection, item);
    const candidate = row.candidates.find((c) => c.commit === chosen);
    if (
      !candidate ||
      JSON.stringify(row.candidates.map((c) => c.commit)) !== JSON.stringify(reviewed)
    )
      throw createAppError("conflict");
    row.versions = 1;
    row.candidates = [candidate];
  },
  async EnrollArtifact() {
    return {
      device: "preview",
      request: "preview",
      review: { comparison_code: "123456", expires_at: "2027-01-01T03:00:00Z" },
    };
  },
  async InspectArtifactEnrollment() {
    return { comparison_code: "123456", expires_at: "2027-01-01T03:00:00Z" };
  },
  async AdmitArtifact() {
    throw createAppError("invalid_argument");
  },
  async PreviewArtifactRecovery() {
    throw createAppError("conflict");
  },
  async RetryArtifactControl() {},
  async RecoverArtifact() {
    throw createAppError("conflict");
  },
  async ResolveArtifactControl() {
    throw createAppError("conflict");
  },
};
