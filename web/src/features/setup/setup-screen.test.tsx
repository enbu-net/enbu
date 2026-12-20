import { describe, expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import { createAppError } from "../../lib/app-error";
import type { SetupStatus } from "../../lib/types";
import { container, queryButton, renderAndSettle, settle, setupDom } from "../../test/dom";
import { m } from "../../paraglide/messages";
import { SetupScreen } from "./setup-screen";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));

setupDom();

function status(extra: Partial<SetupStatus> = {}): SetupStatus {
  return {
    action: "install",
    version: "v1.2.0",
    installedVersion: "",
    directory: "C:\\Users\\you\\AppData\\Local\\Programs\\enbu",
    installed: false,
    ...extra,
  };
}

async function click(label: string) {
  const button = queryButton(label);
  expect(button, label).not.toBeNull();
  button?.click();
  await settle();
}

describe("SetupScreen", () => {
  it("installs, then opens the installed app", async () => {
    vi.mocked(backend).GetSetupStatus.mockResolvedValue(status());
    vi.mocked(backend).InstallApp.mockResolvedValueOnce(
      status({ action: "reinstall", installed: true, installedVersion: "1.2.0" }),
    );
    await renderAndSettle(<SetupScreen />);
    expect(container.textContent).toContain("Install enbu");
    expect(container.textContent).toContain("Version v1.2.0");
    expect(container.textContent).toContain("C:\\Users\\you\\AppData\\Local\\Programs\\enbu");

    await click("Install");
    expect(backend.InstallApp).toHaveBeenCalledTimes(1);
    expect(container.textContent).toContain("enbu is ready");

    await click("Open enbu");
    expect(backend.LaunchInstalledApp).toHaveBeenCalledTimes(1);
  });

  it("offers an update over an older installation", async () => {
    vi.mocked(backend).GetSetupStatus.mockResolvedValue(
      status({ action: "update", installed: true, installedVersion: "1.1.0" }),
    );
    await renderAndSettle(<SetupScreen />);
    expect(container.textContent).toContain("Update enbu");
    expect(container.textContent).toContain("installed: 1.1.0");
    expect(queryButton("Update")).not.toBeNull();
  });

  it("shows a failed install and lets the person try again", async () => {
    vi.mocked(backend).GetSetupStatus.mockResolvedValue(status());
    vi.mocked(backend).InstallApp.mockRejectedValueOnce(createAppError("internal"));
    await renderAndSettle(<SetupScreen />);
    await click("Install");
    expect(container.textContent).toContain(m.error_internal());
    expect(container.textContent).not.toContain("enbu is ready");
    expect(queryButton("Install")).not.toBeNull();
  });
});
