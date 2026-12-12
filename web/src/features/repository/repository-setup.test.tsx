import { act } from "react";
import { expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import { m } from "../../paraglide/messages";
import {
  container,
  renderAndSettle,
  queryButton,
  settle,
  setupDom,
  typeInto,
  withSession,
} from "../../test/dom";
import { defined } from "../../test/must";
import { RepositorySetup } from "./repository-setup";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
setupDom();

it("creates only the selected artifact repository and reloads the folder", async () => {
  const reloadAll = vi.fn(async () => {});
  await renderAndSettle(withSession(<RepositorySetup path="/repo" />, { reloadAll }));
  const create = defined(queryButton(m.artifact_init()));
  expect(create.disabled).toBe(true);
  typeInto(container.querySelector("#init-storage"), " s3://team/files ");
  await act(async () => create.click());
  await settle();
  expect(backend.InitArtifact).toHaveBeenCalledWith("/repo", "s3://team/files");
  expect(reloadAll).toHaveBeenCalledOnce();
});
it("requires sign-in for a GHCR suggestion and permits an alternate registry", async () => {
  vi.mocked(backend.SuggestStorage).mockResolvedValueOnce("oci://ghcr.io/org/team");
  await renderAndSettle(
    withSession(<RepositorySetup path="/repo" />, {
      status: { authenticated: false, workspace_configured: false },
    }),
  );
  expect(queryButton(m.auth_connect())).not.toBeNull();
  typeInto(container.querySelector("#init-storage"), "oci://registry.test/repo");
  expect(defined(queryButton(m.artifact_init())).disabled).toBe(false);
  expect(backend.InitArtifact).not.toHaveBeenCalled();
});
