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
  await expect(pending).resolves.toBe("");
  await expect(panel.exchange("github:first", "fixture", "draft")).resolves.toBe(false);
  auth.mockResolvedValue({ authenticated: false, workspace_configured: true });
  await panel.exchange("local", "fixture");
  await expect(panel.exchange("local", "fixture", "local value")).resolves.toBe(true);
  auth.mockResolvedValue({ ...second, workspace_configured: true });
  await expect(panel.exchange("local", "fixture")).resolves.toBe("local value");
});
