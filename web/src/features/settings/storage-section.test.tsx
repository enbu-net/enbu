import { expect, it, vi } from "vite-plus/test";
import { container, setupDom, renderAndSettle, withSession } from "../../test/dom";
import { backend } from "../../lib/backend";
import { StorageSection } from "./storage-section";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
setupDom();
it("shows the selected storage and device without offering a storage rewrite", async () => {
  await renderAndSettle(
    withSession(<StorageSection />, {
      repo: { path: "/repo", artifact: "selection", has_remote: false, storage: "s3://team" },
    }),
  );
  expect(container.textContent).toContain("s3://team");
  expect(container.textContent).toContain("MLKEM768-X25519");
  expect(container.querySelector("input")).toBeNull();
});
it("does not request a key before a workspace exists", async () => {
  await renderAndSettle(withSession(<StorageSection />));
  expect(backend.GetIdentity).not.toHaveBeenCalled();
});
