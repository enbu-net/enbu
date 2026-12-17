import { describe, expect, it, vi } from "vite-plus/test";
import { DotenvDrafts, DotenvDraftSession } from "./dotenv-drafts";

describe("in-memory dotenv drafts", () => {
  it("recovers the exact session draft after closing a panel and clears it explicitly", () => {
    const host = new DotenvDrafts();
    expect(host.exchange("local", "workspace-one", "{fixture}")).toBe(true);
    expect(host.exchange("local", "other-workspace", undefined)).toBe("");
    expect(host.exchange("local", "workspace-one", undefined)).toBe("{fixture}");
    expect(new DotenvDrafts().exchange("local", "workspace-one", undefined)).toBe("");
    expect(host.exchange("local", "workspace-one", "")).toBe(true);
    expect(host.exchange("local", "workspace-one", undefined)).toBe("");
  });

  it("allows replacements but never evicts another acknowledged draft when full", () => {
    const host = new DotenvDrafts();
    for (let i = 0; i < 8; i++) expect(host.exchange("local", String(i), "fixture")).toBe(true);
    expect(host.exchange("local", "overflow", "fixture")).toBe(false);
    expect(host.exchange("local", "0", "updated fixture")).toBe(true);
    expect(host.exchange("local", "0", undefined)).toBe("updated fixture");
    expect(host.exchange("local", "1", undefined)).toBe("fixture");
  });
});

const first = { authenticated: true, username: "First", workspace_configured: false };
const second = { authenticated: true, username: "Second", workspace_configured: false };

it("keeps a confirmed owner only in the host session and drops cached state on identity change", async () => {
  const store = new DotenvDrafts();
  const auth = vi.fn(async (): Promise<unknown> => first);
  const panel = new DotenvDraftSession(store, auth);
  await expect(panel.exchange("github:first", "fixture", "draft")).resolves.toBe(false);
  await expect(panel.exchange("github:first", "fixture")).resolves.toBe("");
  await expect(panel.exchange("github:first", "fixture", "draft")).resolves.toBe(true);
  expect(auth).toHaveBeenCalledOnce();
  await expect(
    new DotenvDraftSession(store, auth).exchange("github:first", "fixture"),
  ).resolves.toBe("draft");
  auth.mockResolvedValue(second);
  panel.observe(second);
  await expect(panel.exchange("github:second", "fixture")).resolves.toBe("");
  auth.mockResolvedValue(first);
  await expect(panel.exchange("github:first", "fixture")).resolves.toBe("");
});

it("invalidates a pending grant and keeps local workspace drafts independent of incidental login", async () => {
  const store = new DotenvDrafts();
  let finish: (status: unknown) => void = () => {};
  const auth = vi.fn(
    (): Promise<unknown> =>
      new Promise((done) => {
        finish = done;
      }),
  );
  const panel = new DotenvDraftSession(store, auth);
  const pending = panel.exchange("github:first", "fixture");
  panel.invalidate();
  finish(first);
  await expect(pending).resolves.toBe(false);
  await expect(panel.exchange("github:first", "fixture", "draft")).resolves.toBe(false);
  auth.mockResolvedValue({ authenticated: false, workspace_configured: true });
  await panel.exchange("local", "fixture");
  await expect(panel.exchange("local", "fixture", "local value")).resolves.toBe(true);
  auth.mockResolvedValue({ ...second, workspace_configured: true });
  await expect(panel.exchange("local", "fixture")).resolves.toBe("local value");
});

it("blocks reads and writes while auth is unknown without discarding an acknowledged draft", async () => {
  const store = new DotenvDrafts();
  const auth = vi.fn(async (): Promise<unknown> => first);
  const panel = new DotenvDraftSession(store, auth);
  const owner = "github:first";
  await panel.exchange(owner, "fixture");
  await expect(panel.exchange(owner, "fixture", "retained test draft")).resolves.toBe(true);
  const observe = panel.beginObservation();
  observe(undefined);
  await expect(panel.exchange(owner, "fixture", "do not retain")).resolves.toBe(false);
  auth.mockRejectedValueOnce(new Error("fixture keyring busy"));
  await expect(panel.exchange(owner, "fixture")).resolves.toBe(false);
  await expect(panel.exchange(owner, "fixture", "do not retain")).resolves.toBe(false);
  await expect(panel.exchange(owner, "fixture")).resolves.toBe("retained test draft");
});

it("distinguishes local auth ambiguity from confirmed logout and ignores stale observations", async () => {
  const store = new DotenvDrafts();
  const auth = vi.fn(async (): Promise<unknown> => first);
  const panel = new DotenvDraftSession(store, auth);
  const owner = "github:first";
  await panel.exchange(owner, "fixture");
  await expect(panel.exchange(owner, "fixture", "retained test draft")).resolves.toBe(true);
  panel.beginObservation()({
    authenticated: false,
    workspace_configured: true,
    github_auth_unknown: true,
  });
  await expect(panel.exchange(owner, "fixture", "do not retain")).resolves.toBe(false);
  const staleLogout = panel.beginObservation();
  const fresh = panel.beginObservation();
  const restoring = panel.exchange(owner, "fixture");
  fresh(first);
  await expect(restoring).resolves.toBe("retained test draft");
  staleLogout({ authenticated: false, workspace_configured: true });
  await expect(panel.exchange(owner, "fixture")).resolves.toBe("retained test draft");
  panel.beginObservation()({ authenticated: false, workspace_configured: true });
  await expect(panel.exchange(owner, "fixture", "do not retain")).resolves.toBe(false);
  await expect(panel.exchange(owner, "fixture")).resolves.toBe("");
});

it("waits for a newer same-owner observation without confusing retained and absent files", async () => {
  const store = new DotenvDrafts();
  const owner = "github:first";
  expect(store.exchange(owner, "saved-file", "synthetic prior draft")).toBe(true);
  const auth = vi.fn(async (): Promise<unknown> => first);
  const panel = new DotenvDraftSession(store, auth);
  await expect(panel.exchange(owner, "another-file")).resolves.toBe("");
  await expect(panel.exchange(owner, "saved-file", "unobserved")).resolves.toBe(false);
  let previous: (status: unknown) => void = () => {};
  auth.mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        previous = resolve;
      }),
  );
  const restoring = panel.exchange(owner, "saved-file");
  const fresh = panel.beginObservation();
  previous(first);
  fresh(first);
  await expect(restoring).resolves.toBe("synthetic prior draft");
});

it("re-enables the same opened file after unknown auth without replacing its draft", async () => {
  const store = new DotenvDrafts();
  const panel = new DotenvDraftSession(store, async () => first);
  const owner = "github:first";
  await panel.exchange(owner, "saved-file");
  await expect(panel.exchange(owner, "saved-file", "prior draft")).resolves.toBe(true);
  panel.beginObservation()(undefined);
  await expect(panel.exchange(owner, "saved-file", "edit")).resolves.toBe(false);
  expect(store.exchange(owner, "saved-file", undefined)).toBe("prior draft");
  panel.beginObservation()(first);
  await expect(panel.exchange(owner, "saved-file", "edit")).resolves.toBe(true);
  await expect(panel.exchange(owner, "saved-file", "")).resolves.toBe(true);
});
