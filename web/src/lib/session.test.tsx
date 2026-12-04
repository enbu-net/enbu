import { useEffect, act } from "react";
import { describe, expect, it, vi } from "vite-plus/test";
import { backend } from "./backend";
import { SessionProvider, useSession, type Session } from "./session";
import { noRepo } from "./types";
import { root, settle, setupDom } from "../test/dom";
import { defined } from "../test/must";

vi.mock("./backend", async () => ({
  backend: (await import("../test/backend-mock")).createBackendMock(),
}));

setupDom();

const mocked = vi.mocked(backend);

async function renderSession() {
  const latest: { session?: Session } = {};
  function Probe() {
    const session = useSession();
    useEffect(() => {
      latest.session = session;
    });
    return null;
  }
  await act(async () => {
    root.render(
      <SessionProvider>
        <Probe />
      </SessionProvider>,
    );
  });
  await settle();
  return () => defined(latest.session, "session");
}

describe("SessionProvider", () => {
  it("loads who is signed in and the selected repository", async () => {
    mocked.GetAuthStatus.mockResolvedValue({ authenticated: true, workspace_configured: false });
    mocked.GetRepoStatus.mockResolvedValueOnce(noRepo);
    const session = await renderSession();

    expect(session().loading).toBe(false);
    expect(session().status?.authenticated).toBe(true);
    expect(session().repo).toEqual(noRepo);
  });

  it("asks again who is signed in when the repository changes", async () => {
    const session = await renderSession();
    mocked.GetAuthStatus.mockClear();
    mocked.GetAuthStatus.mockResolvedValue({ authenticated: false, workspace_configured: true });

    const repo = {
      path: "/s3",
      initialized: true,
      has_remote: false,
      storage_configured: true,
    };
    await act(async () => session().setRepo(repo));
    await settle();

    expect(session().repo).toEqual(repo);
    expect(mocked.GetAuthStatus).toHaveBeenCalledTimes(1);
    expect(session().status?.workspace_configured).toBe(true);
  });

  it("does not keep another repository's sign-in answer when the new one cannot be read", async () => {
    mocked.GetAuthStatus.mockResolvedValue({ authenticated: false, workspace_configured: true });
    const session = await renderSession();
    mocked.GetAuthStatus.mockRejectedValue(new Error("keyring locked"));
    const repo = { path: "/ghcr", initialized: true, has_remote: true, storage_configured: true };
    await act(async () => session().setRepo(repo));
    await settle();

    expect(session().status).toBeNull();
    expect(session().error).not.toBeNull();
  });

  it("reports why the repository could not load instead of offering to pick another", async () => {
    mocked.GetRepoStatus.mockRejectedValueOnce(new Error("config unreadable"));
    const session = await renderSession();
    expect(session().repo).toBeNull();
    expect(session().error?.code).toBe("internal");
    expect(session().loading).toBe(false);
  });
});
