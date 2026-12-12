import { expect, it, vi } from "vite-plus/test";
import { backend } from "../lib/backend";
import { m } from "../paraglide/messages";
import { container, queryButton, renderAndSettle, setupDom, withSession } from "../test/dom";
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
