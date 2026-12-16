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
it.each([
  ["storage_url_invalid", "oci://", m.error_storage_url_invalid()],
  ["network_unreachable", "oci://registry.test/repo", m.error_network_unreachable()],
])(
  "tells how to fix a %s setup failure instead of an unexpected error",
  async (code, url, text) => {
    vi.mocked(backend.InitArtifact).mockRejectedValueOnce({ code, message: "", params: {} });
    await renderAndSettle(withSession(<RepositorySetup path="/repo" />));
    typeInto(container.querySelector("#init-storage"), url);
    await act(async () => defined(queryButton(m.artifact_init())).click());
    await settle();
    expect(container.textContent).toContain(text);
    expect(container.textContent).not.toContain(m.error_internal());
  },
);
