import { act } from "react";
import { describe, expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import { createAppError } from "../../lib/app-error";
import {
  container,
  queryButton,
  root,
  settle,
  setupDom,
  typeInto,
  withSession,
} from "../../test/dom";
import { StorageSection } from "./storage-section";
import { defined } from "../../test/must";
vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
setupDom();
const mocked = vi.mocked(backend);
async function render(storage = "oci://ghcr.io/octo/app-enbu") {
  const reloadRepo = vi.fn(async () => {});
  act(() =>
    root.render(
      withSession(<StorageSection />, {
        repo: {
          path: "/app",
          initialized: true,
          has_remote: false,
          storage_configured: true,
          storage,
        },
        reloadRepo,
      }),
    ),
  );
  await settle();
  return reloadRepo;
}
describe("StorageSection", () => {
  it("requires paused writes and migrates with S3 options in the URL", async () => {
    const reload = await render();
    const input = defined(
      container.querySelector<HTMLInputElement>('input:not([type="checkbox"])'),
    );
    await act(async () => typeInto(input, "s3://bucket/team?region=eu-west-1"));
    expect(queryButton("Migrate storage")?.disabled).toBe(true);
    const boxes = container.querySelectorAll<HTMLInputElement>('input[type="checkbox"]');
    act(() => boxes[0]?.click());
    await act(async () => queryButton("Migrate storage")?.click());
    await settle();
    expect(mocked.ChangeStorage).toHaveBeenCalledWith("s3://bucket/team?region=eu-west-1");
    expect(reload).toHaveBeenCalledTimes(1);
    expect(container.textContent).toContain("follows it on its next operation");
  });
  it("keeps the form and shows a localized failure when migration fails", async () => {
    const reload = await render();
    mocked.ChangeStorage.mockRejectedValueOnce(createAppError("access_denied"));
    await act(async () =>
      typeInto(
        container.querySelector<HTMLInputElement>('input:not([type="checkbox"])'),
        "oci://registry.example/team",
      ),
    );
    const boxes = container.querySelectorAll<HTMLInputElement>('input[type="checkbox"]');
    act(() => boxes[0]?.click());
    await act(async () => queryButton("Migrate storage")?.click());
    await settle();
    expect(container.textContent).toContain("Access was denied.");
    expect(reload).not.toHaveBeenCalled();
    expect(queryButton("Migrate storage")?.disabled).toBe(false);
  });
  it("starts the workspace over in storage the backend picks once confirmed", async () => {
    const reload = await render();
    expect(container.textContent).toContain(
      "Member history: 0% of what enbu can read (2 changes).",
    );
    expect(queryButton("Start over")?.disabled).toBe(true);
    const boxes = container.querySelectorAll<HTMLInputElement>('input[type="checkbox"]');
    act(() => boxes[1]?.click());
    await act(async () => queryButton("Start over")?.click());
    await settle();
    expect(mocked.RefoundWorkspace).toHaveBeenCalledWith("");
    expect(reload).toHaveBeenCalledTimes(1);
    expect(container.textContent).toContain(
      "Started the workspace over at oci://ghcr.io/o/r-enbu-2 and moved 1 environment(s).",
    );
  });
  it("shows the new storage once the workspace moved elsewhere", async () => {
    await render();
    await render("oci://ghcr.io/octo/app-enbu-2");
    const input = defined(
      container.querySelector<HTMLInputElement>('input:not([type="checkbox"])'),
    );
    expect(input.value).toBe("oci://ghcr.io/octo/app-enbu-2");
  });
  it("warns when the member history is nearly full", async () => {
    mocked.ControlUsage.mockResolvedValueOnce({
      controls: 8000,
      max_controls: 10000,
      bytes: 1,
      max_bytes: 33554432,
      near_limit: true,
    });
    await render();
    expect(container.textContent).toContain("80% of what enbu can read");
    expect(container.textContent).toContain("nearly filled the history");
  });
});
