import { act } from "react";
import { beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import type { Session } from "../../lib/session";
import { noRepo, type RepoInfo } from "../../lib/types";
import { displayError } from "../../lib/app-error";
import {
  container,
  labelledInput,
  queryButton,
  root,
  settle,
  setupDom,
  submitForm,
  typeInto,
  withSession,
} from "../../test/dom";
import { Welcome } from "./welcome";
import { nth } from "../../test/must";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
vi.mock("../../lib/platform", () => ({
  openURL: vi.fn(),
  onProgress: () => () => {},
}));

setupDom();

const mocked = vi.mocked(backend);

function repoInfo(overrides: Partial<RepoInfo> = {}): RepoInfo {
  return {
    path: "/home/octo/app",
    owner: "octo",
    repo: "app",
    initialized: true,
    has_remote: true,
    storage_configured: true,
    ...overrides,
  };
}

async function renderWelcome(session: Partial<Session> = {}) {
  const setRepo = vi.fn();
  await act(async () => {
    root.render(
      <>
        {withSession(<Welcome />, {
          status: { authenticated: false, workspace_configured: false },
          setRepo,
          ...session,
        })}
      </>,
    );
  });
  await settle();
  return setRepo;
}

function steps() {
  return Array.from(container.querySelectorAll("details"));
}

describe("Welcome", () => {
  beforeEach(() => {
    mocked.ListRepositories.mockReset();
    mocked.ListRepositories.mockResolvedValue([]);
    mocked.SelectRepository.mockReset();
    mocked.BrowseRepository.mockReset();
  });

  it("shows why the sign-in could not be read, with a retry, beside the folder actions", async () => {
    const reloadAll = vi.fn(async () => {});
    await renderWelcome({ status: null, error: displayError("keyring_locked"), reloadAll });
    expect(container.textContent).toContain("The OS keyring is locked");
    expect(container.textContent).toContain("Open folder…");
    await act(async () => queryButton("Try again")?.click());
    expect(reloadAll).toHaveBeenCalledOnce();
  });

  it("titles the screen with h1 and names each section with h2", async () => {
    await renderWelcome();
    expect(container.querySelector("h1")?.textContent).toBe("enbu");
    const sections = Array.from(container.querySelectorAll("section h2")).map((h) => h.textContent);
    expect(sections).toEqual(["Start", "Recent", "Getting started"]);
    for (const section of container.querySelectorAll("section")) {
      const id = section.getAttribute("aria-labelledby");
      expect(id && section.querySelector(`h2[id="${id}"]`)).toBeTruthy();
    }
  });

  it("opens the folder the picker returns", async () => {
    const chosen = repoInfo();
    mocked.BrowseRepository.mockResolvedValueOnce(chosen);
    const setRepo = await renderWelcome();
    await act(async () => queryButton("Open folder…")?.click());
    await settle();
    expect(setRepo).toHaveBeenCalledWith(chosen);
  });

  it("stays when the folder picker is cancelled", async () => {
    mocked.BrowseRepository.mockResolvedValueOnce(noRepo);
    const setRepo = await renderWelcome();
    await act(async () => queryButton("Open folder…")?.click());
    await settle();
    expect(setRepo).not.toHaveBeenCalled();
  });

  it("shows the path field only when asked, and opens the typed path on Enter", async () => {
    const chosen = repoInfo();
    mocked.SelectRepository.mockResolvedValueOnce(chosen);
    const setRepo = await renderWelcome();
    expect(labelledInput("Folder")).toBeNull();

    act(() => queryButton("Enter a path…")?.click());
    const input = labelledInput("Folder");
    expect(document.activeElement).toBe(input);
    expect(input?.placeholder).toBe("C:\\Users\\you\\src\\your-repo");
    expect(queryButton("Continue")?.disabled).toBe(true);
    typeInto(input, " /home/octo/app ");
    await act(async () => submitForm(input));
    await settle();

    expect(mocked.SelectRepository).toHaveBeenCalledWith("/home/octo/app");
    expect(setRepo).toHaveBeenCalledWith(chosen);
  });

  it("shows a failed selection as a display error", async () => {
    mocked.SelectRepository.mockRejectedValueOnce(new Error("EACCES /secret/path"));
    await renderWelcome();
    act(() => queryButton("Enter a path…")?.click());
    typeInto(labelledInput("Folder"), "/x");
    await act(async () => queryButton("Continue")?.click());
    await settle();
    expect(container.textContent).toContain("An unexpected error occurred");
    expect(container.textContent).not.toContain("EACCES");
  });

  it("lists the repositories opened before and opens one", async () => {
    const other = repoInfo({ path: "/home/octo/other", owner: "", repo: "" });
    mocked.ListRepositories.mockResolvedValueOnce([repoInfo(), other]);
    mocked.SelectRepository.mockResolvedValueOnce(other);
    const setRepo = await renderWelcome();

    expect(queryButton("octo/app")?.textContent).toContain("/home/octo/app");
    await act(async () => queryButton("other")?.click());
    await settle();
    expect(mocked.SelectRepository).toHaveBeenCalledWith("/home/octo/other");
    expect(setRepo).toHaveBeenCalledWith(other);
  });

  it("says where opened repositories appear when there are none", async () => {
    await renderWelcome();
    expect(container.textContent).toContain("Folders you open appear here.");
  });

  it("starts the walkthrough at sign-in and offers it", async () => {
    await renderWelcome();
    expect(steps().map((step) => step.querySelector("summary")?.textContent)).toEqual([
      "Sign in to GitHub",
      "Open your project folder",
      "Create or join the workspace",
      "Get approved",
    ]);
    expect(steps().map((step) => step.open)).toEqual([true, false, false, false]);
    expect(queryButton("Connect with GitHub", steps()[0])).toBeTruthy();
  });

  it("marks sign-in done and opens the next step once signed in", async () => {
    await renderWelcome({
      status: { authenticated: true, workspace_configured: false, username: "octo" },
    });
    expect(nth(steps(), 0).querySelector("summary")?.textContent).toBe("Sign in to GitHub (done)");
    expect(nth(steps(), 0).textContent).toContain("Signed in as octo.");
    expect(queryButton("Connect with GitHub")).toBeNull();
    expect(steps().map((step) => step.open)).toEqual([false, true, false, false]);
  });

  it("tells a joiner to send the fingerprint to the admin", async () => {
    await renderWelcome();
    expect(nth(steps(), 3).textContent).toContain("Send it to the admin");
  });

  it("shows the device code of the sign-in in place of the welcome", async () => {
    mocked.StartOAuthLogin.mockResolvedValueOnce({
      session_id: "session",
      expires_at: new Date(Date.now() + 60_000).toISOString(),
      user_code: "ABCD-1234",
      verification_uri: "https://github.com/login/device",
    });
    await renderWelcome();
    await act(async () => queryButton("Connect with GitHub")?.click());
    await settle();
    expect(container.querySelector("h1")?.textContent).toBe("GitHub Login");
    expect(container.textContent).toContain("ABCD-1234");
  });
});
