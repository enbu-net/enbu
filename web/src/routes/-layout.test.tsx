import { RouterProvider, createMemoryHistory, createRouter } from "@tanstack/react-router";
import { act } from "react";
import { expect, it, vi } from "vite-plus/test";
import { createAppError } from "../lib/app-error";
import { backend } from "../lib/backend";
import type { AuthStatus } from "../lib/types";
import { routeTree } from "../routeTree.gen";
import { container, queryButton, renderAndSettle, setupDom, settle } from "../test/dom";
import { defined } from "../test/must";
import { m } from "../paraglide/messages";

vi.mock("../lib/backend", async () => ({
  backend: (await import("../test/backend-mock")).createBackendMock(),
}));
vi.mock("../lib/platform", () => ({ openURL: vi.fn() }));
setupDom();

it("keeps the sidebar and its folder rows during the next folder's sign-in check", async () => {
  const first = { path: "/first", has_remote: false };
  const second = { path: "/second", has_remote: false };
  const signedOut = { authenticated: false, workspace_configured: false };
  let finishStatus!: (value: AuthStatus) => void;
  const pendingStatus = new Promise<AuthStatus>((resolve) => {
    finishStatus = resolve;
  });
  vi.mocked(backend.GetAuthStatus)
    .mockResolvedValueOnce(signedOut)
    .mockReturnValueOnce(pendingStatus);
  vi.mocked(backend.GetRepoStatus).mockResolvedValue(first);
  vi.mocked(backend.ListRepositories).mockResolvedValue([first, second]);
  vi.mocked(backend.SelectRepository).mockResolvedValue(second);
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });

  await renderAndSettle(<RouterProvider router={router} />);
  const sidebar = defined(container.querySelector("#repository-sidebar"));
  const row = defined(sidebar.querySelector<HTMLButtonElement>('[data-repository-path="/second"]'));

  await act(async () => row.click());
  expect(backend.SelectRepository).toHaveBeenCalledWith(second.path);
  expect(backend.GetAuthStatus).toHaveBeenCalledTimes(2);
  expect(container.querySelector("#repository-sidebar")).toBe(sidebar);
  expect(sidebar.querySelector('[data-repository-path="/second"]')).toBe(row);
  expect(row.getAttribute("aria-current")).toBe("true");

  await act(async () => finishStatus(signedOut));
  expect(container.querySelector("#repository-sidebar")).toBe(sidebar);
});

// The keyring error belongs to the GHCR folder; an S3 folder never needs the
// GitHub login, so it must not show that error while its own status loads.
it("does not show the previous folder's sign-in error while the next folder is checked", async () => {
  const first = {
    path: "/first",
    artifact: "first",
    has_remote: false,
    storage: "oci://ghcr.io/owner/first-enbu",
  };
  const second = {
    path: "/second",
    artifact: "second",
    has_remote: false,
    storage: "s3://bucket/second",
  };
  const locked = { code: "keyring_locked", message: "locked", params: {} };
  vi.mocked(backend.GetAuthStatus)
    .mockReset()
    .mockRejectedValueOnce(locked)
    .mockReturnValueOnce(new Promise<AuthStatus>(() => {}));
  vi.mocked(backend.GetRepoStatus).mockResolvedValue(first);
  vi.mocked(backend.ListRepositories).mockResolvedValue([first, second]);
  vi.mocked(backend.SelectRepository).mockResolvedValue(second);
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });

  await renderAndSettle(<RouterProvider router={router} />);
  const lockedMessage = m.error_keyring_locked();
  expect(container.textContent).toContain(lockedMessage);
  const sidebar = defined(container.querySelector("#repository-sidebar"));
  const row = defined(sidebar.querySelector<HTMLButtonElement>('[data-repository-path="/second"]'));

  await act(async () => row.click());
  expect(backend.GetAuthStatus).toHaveBeenCalledTimes(2);
  expect(container.textContent).not.toContain(lockedMessage);
});

it("switches the active folder from the compact header without leaving settings on cancel or error", async () => {
  const first = { path: "/current", has_remote: false };
  const second = { path: "/replacement", has_remote: false };
  vi.mocked(backend.GetAuthStatus).mockReset().mockResolvedValue({
    authenticated: false,
    workspace_configured: false,
  });
  vi.mocked(backend.GetRepoStatus).mockResolvedValue(first);
  vi.mocked(backend.ListRepositories).mockResolvedValue([first, second]);
  vi.mocked(backend.BrowseRepository)
    .mockResolvedValueOnce({ has_remote: false })
    .mockRejectedValueOnce(createAppError("invalid_argument"))
    .mockResolvedValueOnce(second);
  const router = createRouter({
    routeTree,
    history: createMemoryHistory({ initialEntries: ["/"] }),
  });
  await renderAndSettle(<RouterProvider router={router} />);
  await act(async () => {
    await router.navigate({ to: "/settings" });
  });
  const header = defined(container.querySelector("header"));
  const open = () => defined(queryButton(m.welcome_openFolder(), header), "compact folder picker");

  await act(async () => open().click());
  expect(router.state.location.pathname).toBe("/settings");
  expect(backend.GetAuthStatus).toHaveBeenCalledTimes(1);

  await act(async () => open().click());
  expect(router.state.location.pathname).toBe("/settings");
  expect(container.textContent).toContain(m.error_invalid_argument());
  expect(backend.GetAuthStatus).toHaveBeenCalledTimes(1);

  await act(async () => open().click());
  await settle();
  expect(router.state.location.pathname).toBe("/");
  expect(container.textContent).not.toContain(m.error_invalid_argument());
  const active = container.querySelector<HTMLElement>('[data-repository-path="/replacement"]');
  expect(active?.getAttribute("aria-current")).toBe("true");
  expect(backend.BrowseRepository).toHaveBeenCalledTimes(3);
});
