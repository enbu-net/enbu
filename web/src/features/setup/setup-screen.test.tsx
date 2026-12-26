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
  it("installs, then opens the installed app without another click", async () => {
    vi.mocked(backend).GetSetupStatus.mockResolvedValue(status());
    vi.mocked(backend).InstallApp.mockResolvedValueOnce(
      status({ action: "reinstall", installed: true }),
    );
    await renderAndSettle(<SetupScreen />);
    expect(container.textContent).toContain("C:\\Users\\you\\AppData\\Local\\Programs\\enbu");

    await click("Install");
    expect(backend.InstallApp).toHaveBeenCalledTimes(1);
    expect(backend.LaunchInstalledApp).toHaveBeenCalledTimes(1);
  });

  it("offers to open the app when opening it failed", async () => {
    vi.mocked(backend).GetSetupStatus.mockResolvedValue(status());
    vi.mocked(backend).InstallApp.mockResolvedValueOnce(status({ installed: true }));
    vi.mocked(backend).LaunchInstalledApp.mockRejectedValueOnce(createAppError("internal"));
    await renderAndSettle(<SetupScreen />);
    await click("Install");
    expect(container.textContent).toContain(m.error_internal());

    await click("Open enbu");
    expect(backend.LaunchInstalledApp).toHaveBeenCalledTimes(2);
  });

  it("changes the install location", async () => {
    vi.mocked(backend).GetSetupStatus.mockResolvedValue(status());
    vi.mocked(backend).ChangeSetupDirectory.mockResolvedValueOnce(
      status({ directory: "D:\\Apps\\enbu" }),
    );
    await renderAndSettle(<SetupScreen />);
    await click("Change");
    expect(backend.ChangeSetupDirectory).toHaveBeenCalledTimes(1);
    expect(container.textContent).toContain("D:\\Apps\\enbu");
  });

  it("names the update over an older installation", async () => {
    vi.mocked(backend).GetSetupStatus.mockResolvedValue(
      status({ action: "update", installed: true }),
    );
    await renderAndSettle(<SetupScreen />);
    expect(queryButton("Update")).not.toBeNull();
  });

  it("names the folder enbu cannot write to", async () => {
    vi.mocked(backend).GetSetupStatus.mockResolvedValue(status());
    vi.mocked(backend).InstallApp.mockRejectedValueOnce(
      createAppError("install_folder_denied", { path: "C:\\Program Files\\enbu" }),
    );
    await renderAndSettle(<SetupScreen />);
    await click("Install");
    expect(container.textContent).toContain(
      m.error_install_folder_denied({ path: "C:\\Program Files\\enbu" }),
    );
    expect(queryButton("Change")?.disabled).toBe(false);
  });

  it("shows a failed install and lets the person try again", async () => {
    vi.mocked(backend).GetSetupStatus.mockResolvedValue(status());
    vi.mocked(backend).InstallApp.mockRejectedValueOnce(createAppError("internal"));
    await renderAndSettle(<SetupScreen />);
    await click("Install");
    expect(container.textContent).toContain(m.error_internal());
    expect(backend.LaunchInstalledApp).not.toHaveBeenCalled();
    expect(queryButton("Install")).not.toBeNull();
  });
});
