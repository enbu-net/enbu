import { act } from "react";
import { expect, it, vi } from "vite-plus/test";
import { createAppError } from "../lib/app-error";
import { backend } from "../lib/backend";
import { SessionProvider } from "../lib/session";
import { m } from "../paraglide/messages";
import {
  container,
  queryButton,
  renderAndSettle,
  setupDom,
  typeInto,
  withSession,
} from "../test/dom";
import { defined } from "../test/must";
import { HomePage } from "./index";

vi.mock("../lib/backend", async () => ({
  backend: (await import("../test/backend-mock")).createBackendMock(),
}));
vi.mock("../lib/platform", () => ({ openURL: vi.fn() }));
setupDom();

const repo = { path: "/repo", has_remote: false };
it("opens the artifact setup for a folder without a descriptor", async () => {
  await renderAndSettle(withSession(<HomePage />, { repo }));
  expect(queryButton(m.artifact_init())).not.toBeNull();
  expect(backend.GetArtifacts).not.toHaveBeenCalled();
});
it("opens a configured workspace without a GitHub account when the storage allows it", async () => {
  vi.mocked(backend.GetArtifacts).mockResolvedValue({
    files: [],
    pending: 0,
    outbox: 0,
    recovery: [],
  });
  await renderAndSettle(
    withSession(<HomePage />, {
      repo: { ...repo, artifact: "selected", storage: "s3://team" },
      status: { authenticated: false, workspace_configured: true },
    }),
  );
  expect(backend.GetArtifacts).toHaveBeenCalledWith("/repo", "selected");
  expect(container.textContent).toContain(m.artifact_title());
});
it("requests sign-in before reading a GHCR workspace", async () => {
  await renderAndSettle(
    withSession(<HomePage />, {
      repo: { ...repo, artifact: "selected", storage: "oci://ghcr.io/team/repo" },
      status: { authenticated: false, workspace_configured: false },
    }),
  );
  expect(backend.GetArtifacts).not.toHaveBeenCalled();
  expect(backend.InitArtifact).not.toHaveBeenCalled();
});

const storage = "s3://fixture";
const configured = { ...repo, artifact: "selected", storage };

async function openSetup() {
  vi.mocked(backend.GetArtifacts).mockResolvedValue({
    files: [],
    pending: 0,
    outbox: 0,
    recovery: [],
  });
  await renderAndSettle(
    <SessionProvider>
      <HomePage />
    </SessionProvider>,
  );
  typeInto(defined(container.querySelector("#init-storage")), storage);
}

async function click(label: string) {
  await act(async () => defined(queryButton(label)).click());
}

it("retries only the repository read when creation succeeded", async () => {
  vi.mocked(backend.GetRepoStatus)
    .mockResolvedValueOnce(repo)
    .mockRejectedValueOnce(createAppError("unavailable"))
    .mockResolvedValue(configured);
  await openSetup();
  await click(m.artifact_init());
  expect(container.textContent).toContain(m.error_unavailable());
  expect(queryButton(m.artifact_init())).toBeNull();
  await click(m.common_retry());
  expect(container.textContent).toContain(m.artifact_title());
  expect(backend.InitArtifact).toHaveBeenCalledExactlyOnceWith(repo.path, storage);
});

it("keeps the setup and permits another create when creation itself failed", async () => {
  vi.mocked(backend.GetRepoStatus).mockResolvedValueOnce(repo).mockResolvedValue(configured);
  vi.mocked(backend.InitArtifact).mockRejectedValueOnce(createAppError("unavailable"));
  await openSetup();
  await click(m.artifact_init());
  expect(container.textContent).toContain(m.error_unavailable());
  expect(backend.GetRepoStatus).toHaveBeenCalledOnce();
  await click(m.artifact_init());
  expect(container.textContent).toContain(m.artifact_title());
  expect(backend.InitArtifact).toHaveBeenCalledTimes(2);
});

it("can open another folder after the remembered workspace fails to load", async () => {
  vi.mocked(backend.GetRepoStatus).mockReset().mockRejectedValue(createAppError("conflict"));
  vi.mocked(backend.BrowseRepository)
    .mockResolvedValueOnce({ has_remote: false })
    .mockRejectedValueOnce(createAppError("invalid_argument"))
    .mockResolvedValueOnce(repo);

  await renderAndSettle(
    <SessionProvider>
      <HomePage />
    </SessionProvider>,
  );
  expect(container.textContent).toContain(m.error_conflict());
  expect(queryButton(m.common_retry())).not.toBeNull();

  await click(m.welcome_openFolder());
  expect(container.textContent).toContain(m.error_conflict());
  expect(queryButton(m.artifact_init())).toBeNull();

  await click(m.welcome_openFolder());
  expect(container.textContent).toContain(m.error_invalid_argument());
  expect(queryButton(m.common_retry())).not.toBeNull();

  await click(m.welcome_openFolder());
  expect(container.textContent).not.toContain(m.error_conflict());
  expect(container.textContent).not.toContain(m.error_invalid_argument());
  expect(queryButton(m.artifact_init())).not.toBeNull();
  expect(backend.InitArtifact).not.toHaveBeenCalled();
});

it("does not carry a join document into another scope in the same folder", async () => {
  vi.mocked(backend.GetArtifacts)
    .mockRejectedValueOnce(createAppError("enrollment_required"))
    .mockRejectedValue(createAppError("unavailable"));
  vi.mocked(backend.EnrollArtifact).mockResolvedValueOnce({
    device: "scope-a-device",
    request: "scope-a-document",
    review: {},
  });
  await renderAndSettle(withSession(<HomePage />, { repo: configured }));
  await click(m.artifact_request());
  expect(container.querySelector("#artifact-document")).not.toBeNull();
  await renderAndSettle(
    withSession(<HomePage />, { repo: { ...configured, artifact: "another-selection" } }),
  );
  expect(container.textContent).toContain(m.error_unavailable());
  expect(container.querySelector("#artifact-document")).toBeNull();
  expect(queryButton(m.artifact_request())).toBeNull();
});
