import { act } from "react";
import { describe, expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import { createAppError } from "../../lib/app-error";
import { InitMode, type InitResult, type RepoInfo } from "../../lib/types";
import {
  container,
  queryButton,
  root,
  settle,
  setupDom,
  typeInto,
  withSession,
} from "../../test/dom";
import { m } from "../../paraglide/messages";
import { RepositorySetup } from "./repository-setup";
import { setupStep } from "./setup-step";
import { defined } from "../../test/must";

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
    initialized: false,
    has_remote: false,
    storage_configured: false,
    ...overrides,
  };
}

describe("setupStep", () => {
  it("founds a workspace in any folder, with or without Git", () => {
    expect(setupStep(repoInfo())).toBe("found");
    expect(setupStep(repoInfo({ has_remote: true }))).toBe("found");
    expect(setupStep(repoInfo({ initialized: true }))).toBeNull();
  });

  it("joins the workspace enbu.toml already names", () => {
    expect(setupStep(repoInfo({ storage_configured: true }))).toBe("join");
    expect(setupStep(repoInfo({ storage_configured: true, initialized: true }))).toBeNull();
  });
});

describe("RepositorySetup", () => {
  it("creates v2 only by explicit choice and reloads the selected folder", async () => {
    const reloadAll = vi.fn(async () => {});
    const repo = repoInfo();
    act(() => root.render(withSession(<RepositorySetup step="found" />, { repo, reloadAll })));
    await settle();
    const create = defined(queryButton(m.artifact_init()));
    expect(create.disabled).toBe(true);
    typeInto(container.querySelector("#init-storage"), " s3://team/workspace ");
    await act(async () => create.click());
    await settle();
    expect(mocked.InitArtifact).toHaveBeenCalledWith(repo.path, "s3://team/workspace");
    expect(mocked.Initialize).not.toHaveBeenCalled();
    expect(reloadAll).toHaveBeenCalledOnce();
  });
  it("founds a workspace in suggested GHCR storage without a Git remote", async () => {
    mocked.SuggestStorage.mockResolvedValueOnce("oci://ghcr.io/octo/app-enbu");
    mocked.Initialize.mockResolvedValueOnce(
      initResult({
        founded: true,
        storage: "oci://ghcr.io/octo/app-enbu",
        ghcr_owner: "octo",
        ghcr_package: "app-enbu",
        ghcr_settings_url: "https://github.com/users/octo/packages/container/app-enbu/settings",
      }),
    );
    const reloadRepo = vi.fn(async () => {});
    act(() => root.render(withSession(<RepositorySetup step="found" />, { reloadRepo })));
    await settle();
    expect(container.querySelector<HTMLInputElement>("#init-storage")?.value).toBe(
      "oci://ghcr.io/octo/app-enbu",
    );

    await act(async () => queryButton("Found workspace")?.click());
    await settle();
    expect(mocked.Initialize).toHaveBeenCalledWith(
      storage("oci://ghcr.io/octo/app-enbu"),
      false,
      "test@device",
    );
    expect(container.textContent).toContain("Inherit access from repository");
    expect(container.textContent).toContain("app-enbu");
    expect(queryButton("Open the package settings on GitHub")).not.toBeNull();
    // A founder is the only reader until another device joins.
    expect(container.textContent).toContain("If you lose it, nobody can.");
    expect(reloadRepo).not.toHaveBeenCalled();

    await act(async () => queryButton("Continue")?.click());
    await settle();
    expect(reloadRepo).toHaveBeenCalledTimes(1);
  });

  it("asks to share a GHCR package even when its settings page is unknown", async () => {
    mocked.SuggestStorage.mockResolvedValueOnce("oci://ghcr.io/octo/app-enbu");
    mocked.Initialize.mockResolvedValueOnce(
      initResult({
        founded: true,
        storage: "oci://ghcr.io/octo/app-enbu",
        ghcr_owner: "octo",
        ghcr_package: "app-enbu",
      }),
    );
    act(() => root.render(withSession(<RepositorySetup step="found" />)));
    await settle();
    await act(async () => queryButton("Found workspace")?.click());
    await settle();
    expect(container.textContent).toContain("Inherit access from repository");
    expect(queryButton("Open the package settings on GitHub")).toBeNull();
  });

  it("allows custom storage when the GHCR suggestion is unavailable", async () => {
    mocked.Initialize.mockResolvedValueOnce(initResult());
    const reloadRepo = vi.fn(async () => {});
    act(() => root.render(withSession(<RepositorySetup step="found" />, { reloadRepo })));
    await settle();
    expect(container.textContent).toContain("Could not suggest a GHCR location");
    expect(queryButton("Found workspace")?.disabled).toBe(true);

    const input = defined(container.querySelector<HTMLInputElement>("#init-storage"));
    await act(async () => typeInto(input, "s3://bucket/team?region=eu-west-1&path_style=true"));
    await act(async () => queryButton("Found workspace")?.click());
    await settle();
    expect(mocked.Initialize).toHaveBeenCalledWith(
      "s3://bucket/team?region=eu-west-1&path_style=true",
      false,
      "test@device",
    );
    expect(reloadRepo).toHaveBeenCalledTimes(1);
  });

  it("shows why no GHCR location could be suggested, and checks the sign-in again", async () => {
    mocked.SuggestStorage.mockRejectedValueOnce(createAppError("keyring_locked"));
    const reloadAll = vi.fn(async () => {});
    act(() => root.render(withSession(<RepositorySetup step="found" />, { reloadAll })));
    await settle();
    expect(container.textContent).toContain("The OS keyring is locked");
    expect(container.querySelector("#init-storage")).not.toBeNull();
    await act(async () => queryButton("Check again")?.click());
    await settle();
    expect(reloadAll).toHaveBeenCalledOnce();
  });

  it("explains that storage options go in the URL", async () => {
    act(() => root.render(withSession(<RepositorySetup step="found" />)));
    await settle();
    expect(container.textContent).toContain("Options go in the URL");
    expect(container.querySelectorAll('input[type="checkbox"]')).toHaveLength(0);
  });

  it("does not ask for a GitHub remote the repository already has", async () => {
    const repo = repoInfo({ has_remote: true });
    act(() => root.render(withSession(<RepositorySetup step="found" />, { repo })));
    await settle();
    expect(queryButton("Open the step-by-step guide")).toBeNull();
    expect(container.textContent).toContain("Could not suggest a GHCR location");
  });

  it("joins with an invite code from a folder without enbu.toml", async () => {
    mocked.Initialize.mockResolvedValueOnce(initResult({ pending: true }));
    const reloadRepo = vi.fn(async () => {});
    act(() => root.render(withSession(<RepositorySetup step="found" />, { reloadRepo })));
    await settle();
    expect(queryButton("Join")?.hasAttribute("disabled")).toBe(true);
    await act(async () => typeIntoTextarea(container.querySelector("#init-invite"), "enbu1-abc\n"));
    await act(async () => queryButton("Join")?.click());
    await settle();
    expect(mocked.AcceptInvite).toHaveBeenCalledWith("enbu1-abc\n");
    expect(mocked.Initialize).toHaveBeenCalledWith(storage(""), false, "test@device");
    expect(reloadRepo).toHaveBeenCalledTimes(1);
  });

  it("shows why an invite code was refused", async () => {
    mocked.AcceptInvite.mockRejectedValueOnce(createAppError("invite_invalid"));
    act(() => root.render(withSession(<RepositorySetup step="found" />)));
    await settle();
    await act(async () => typeIntoTextarea(container.querySelector("#init-invite"), "hello"));
    await act(async () => queryButton("Join")?.click());
    await settle();
    expect(container.textContent).toContain("This is not an enbu invite code.");
    expect(mocked.Initialize).not.toHaveBeenCalled();
    const field = container.querySelector<HTMLTextAreaElement>("#init-invite");
    expect(field?.getAttribute("aria-invalid")).toBe("true");
    expect(
      container.querySelector(`#${field?.getAttribute("aria-describedby")}`)?.textContent,
    ).toContain("This is not an enbu invite code.");
    // Editing the code clears the error about the old one.
    await act(async () => typeIntoTextarea(field, "enbu1-new"));
    expect(container.textContent).not.toContain("This is not an enbu invite code.");
    expect(field?.getAttribute("aria-invalid")).toBeNull();
  });

  it("joins the workspace in enbu.toml and reloads", async () => {
    mocked.Initialize.mockResolvedValueOnce(initResult());
    const reloadRepo = vi.fn(async () => {});
    act(() => root.render(withSession(<RepositorySetup step="join" />, { reloadRepo })));
    await settle();
    await act(async () => queryButton("Set up")?.click());
    await settle();
    expect(mocked.Initialize).toHaveBeenCalledWith(storage(""), false, "test@device");
    expect(reloadRepo).toHaveBeenCalledTimes(1);
  });

  it("goes on to the dashboard, which waits for approval", async () => {
    mocked.Initialize.mockResolvedValueOnce(initResult({ pending: true }));
    const reloadRepo = vi.fn(async () => {});
    act(() => root.render(withSession(<RepositorySetup step="join" />, { reloadRepo })));
    await settle();
    await act(async () => queryButton("Set up")?.click());
    await settle();
    expect(reloadRepo).toHaveBeenCalledTimes(1);
    expect(container.textContent).not.toContain("Continue");
  });

  it("asks to join under the name the person gives", async () => {
    mocked.Initialize.mockResolvedValueOnce(initResult());
    act(() => root.render(withSession(<RepositorySetup step="join" />)));
    await settle();
    const input = defined(container.querySelector<HTMLInputElement>("#init-device-name"));
    expect(input.value).toBe("test@device");
    await act(async () => typeInto(input, "  Kota's PC "));
    await act(async () => queryButton("Set up")?.click());
    await settle();
    expect(mocked.Initialize).toHaveBeenCalledWith(storage(""), false, "Kota's PC");
  });

  it("offers to trust a changed root only after trust_root_changed", async () => {
    mocked.Initialize.mockRejectedValueOnce(
      createAppError("trust_root_changed", { configured: "c-new" }),
    ).mockResolvedValueOnce(initResult({ replaced_genesis: "c-old" }));
    act(() => root.render(withSession(<RepositorySetup step="join" />)));
    expect(queryButton("Trust the new root")).toBeNull();
    await act(async () => queryButton("Set up")?.click());
    await settle();
    expect(container.textContent).toContain("c-new");

    await act(async () => queryButton("Trust the new root")?.click());
    await settle();
    expect(mocked.Initialize).toHaveBeenLastCalledWith(storage(""), true, "test@device");
    expect(container.textContent).toContain("c-old");
    // This device was already a member, so it did not found the workspace.
    expect(container.textContent).not.toContain("Workspace founded");
  });
});

function storage(url: string): string {
  return url;
}

function initResult(overrides: Partial<InitResult> = {}): InitResult {
  return {
    public_key: "age1test",
    environment: "default",
    workspace_id: "w",
    control_genesis: "",
    key_created: false,
    mode: InitMode.InitModeJoin,
    has_content: false,
    can_decrypt: null,
    device_id: "d".repeat(64),
    fingerprint: "aaaa-bbbb",
    name: "",
    pending: false,
    storage: "oci://registry.example/team",
    founded: false,
    warnings: [],
    ...overrides,
  };
}

function typeIntoTextarea(textarea: HTMLTextAreaElement | null, value: string) {
  if (!textarea) return;
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")?.set?.call(
    textarea,
    value,
  );
  textarea.dispatchEvent(new Event("input", { bubbles: true }));
}
