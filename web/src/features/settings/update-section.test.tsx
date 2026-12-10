import { act } from "react";
import { describe, expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import { UpdateMethod, type UpdateStatus } from "../../lib/types";
import { container, queryButton, root, settle, setupDom } from "../../test/dom";
import { homebrewCommand, updateAdvice } from "./update-advice";
import { UpdateSection } from "./update-section";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));

setupDom();

function status(
  method: UpdateMethod,
  available: boolean,
  extra: Partial<UpdateStatus> = {},
): UpdateStatus {
  return {
    method,
    current: "v0.9.0",
    latest: available ? "v0.10.0" : "v0.9.0",
    available,
    url: "https://github.com/enbu-net/enbu/releases/tag/v0.10.0",
    ...extra,
  };
}

async function renderAndCheck(result: UpdateStatus) {
  vi.mocked(backend).CheckForUpdate.mockResolvedValueOnce(result);
  await act(async () => root.render(<UpdateSection />));
  await act(async () => queryButton("Check for updates")?.click());
  await settle();
}

describe("updateAdvice", () => {
  it("follows who updates the installation", () => {
    expect(updateAdvice(status(UpdateMethod.MethodSelf, true))).toBe("install");
    expect(updateAdvice(status(UpdateMethod.MethodHomebrew, true))).toBe("homebrew");
    expect(updateAdvice(status(UpdateMethod.MethodSystemPackage, true))).toBe("system_package");
    expect(updateAdvice(status(UpdateMethod.MethodManual, true))).toBe("manual");
    expect(updateAdvice(status(UpdateMethod.MethodDevelopment, true))).toBeNull();
    expect(updateAdvice(status(UpdateMethod.MethodEditor, true))).toBeNull();
    expect(updateAdvice(status(UpdateMethod.MethodSelf, false))).toBeNull();
  });
});

describe("UpdateSection", () => {
  it("says the app is up to date", async () => {
    await renderAndCheck(status(UpdateMethod.MethodSelf, false));
    expect(container.textContent).toContain("enbu is up to date.");
    expect(queryButton("Update")).toBeNull();
  });

  it("installs a newer release and restarts", async () => {
    vi.mocked(backend).InstallUpdate.mockResolvedValueOnce(
      status(UpdateMethod.MethodSelf, false, { current: "v0.10.0", latest: "v0.10.0" }),
    );
    await renderAndCheck(status(UpdateMethod.MethodSelf, true));
    expect(container.textContent).toContain("v0.10.0 is available.");
    expect(container.querySelector("a")?.getAttribute("href")).toContain("v0.10.0");

    await act(async () => queryButton("Update")?.click());
    await settle();
    expect(backend.InstallUpdate).toHaveBeenCalledTimes(1);
    expect(container.textContent).toContain("v0.10.0 is installed.");

    await act(async () => queryButton("Restart")?.click());
    expect(backend.RestartApp).toHaveBeenCalledTimes(1);
  });

  it("shows why a verification failed and lets the person try again", async () => {
    vi.mocked(backend).InstallUpdate.mockRejectedValueOnce({ code: "update_unverified" });
    await renderAndCheck(status(UpdateMethod.MethodSelf, true));
    await act(async () => queryButton("Update")?.click());
    await settle();
    expect(container.textContent).toContain("failed signature verification");
    expect(queryButton("Update")).not.toBeNull();
  });

  it("points Homebrew installs to brew", async () => {
    await renderAndCheck(status(UpdateMethod.MethodHomebrew, true));
    expect(container.textContent).toContain(homebrewCommand);
    expect(queryButton("Update")).toBeNull();
  });

  it("points package and read-only installs to the release page", async () => {
    await renderAndCheck(status(UpdateMethod.MethodSystemPackage, true));
    expect(container.textContent).toContain("package manager");
    await renderAndCheck(status(UpdateMethod.MethodManual, true));
    expect(container.textContent).toContain("cannot write to");
  });

  it("says a development build is not updated", async () => {
    const development = status(UpdateMethod.MethodDevelopment, false);
    delete development.latest;
    await renderAndCheck(development);
    expect(container.textContent).toContain("development build");
  });

  it("shows a failed check", async () => {
    vi.mocked(backend).CheckForUpdate.mockRejectedValueOnce({ code: "unavailable" });
    await act(async () => root.render(<UpdateSection />));
    await act(async () => queryButton("Check for updates")?.click());
    await settle();
    expect(container.textContent).toContain("unavailable");
  });
});
