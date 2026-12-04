import { act } from "react";
import { describe, expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import { container, root, settle, setupDom, withSession } from "../../test/dom";
import { NearLimitHint } from "./near-limit-hint";
vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
setupDom();
const mocked = vi.mocked(backend);
const repo = {
  path: "/app",
  initialized: true,
  has_remote: false,
  storage_configured: true,
  storage: "oci://ghcr.io/octo/app-enbu",
};
async function render() {
  act(() => root.render(withSession(<NearLimitHint />, { repo })));
  await settle();
}
describe("NearLimitHint", () => {
  it("says nothing while the member history has room", async () => {
    await render();
    expect(container.textContent).toBe("");
  });
  it("points an admin at starting over when the history is nearly full", async () => {
    mocked.ControlUsage.mockResolvedValueOnce({
      controls: 9000,
      max_controls: 10000,
      bytes: 1,
      max_bytes: 33554432,
      near_limit: true,
    });
    await render();
    expect(container.textContent).toContain("Settings → Workspace storage");
  });
});
