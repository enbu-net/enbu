import { act } from "react";
import { describe, expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import { FileCondition } from "../../lib/types";
import { container, openDialog, queryButton, root, setupDom } from "../../test/dom";
import { changedFiles, toBase64 } from "./file-state";
import { FilesPanel } from "./files-panel";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));

setupDom();

const mocked = vi.mocked(backend);
const target = { workspace_id: "w", environment: "default", incarnation: "i" };

async function renderPanel(onError = vi.fn()) {
  await act(async () => {
    root.render(
      <FilesPanel
        repoPath="/repo"
        target={target}
        reloadKey="0"
        transfer={async (_op, task) => task()}
        onChanged={async () => {}}
        onError={onError}
      />,
    );
  });
  return onError;
}

describe("files panel", () => {
  it("encodes bytes as standard base64, in chunks", () => {
    expect(toBase64(new Uint8Array([0, 255, 1]))).toBe("AP8B");
    expect(toBase64(new Uint8Array(0x10001)).length).toBe(Math.ceil(0x10001 / 3) * 4);
  });

  it("sends only the files changed here", () => {
    expect(
      changedFiles({
        environment: "default",
        output: ".env",
        set_aside: [],
        files: [
          { path: "a", state: FileCondition.FileChanged, pushable: true },
          { path: "b", state: FileCondition.FileOutdated, pushable: false },
          { path: "c", state: FileCondition.FileDiverged, pushable: true },
        ],
      }),
    ).toEqual(["a", "c"]);
    expect(changedFiles(null)).toEqual([]);
  });

  it("adds a chosen file where the person says the team saves it", async () => {
    await renderPanel();
    expect(container.textContent).toContain("No files yet.");
    const input = container.querySelector<HTMLInputElement>('[data-testid="add-file-input"]');
    const file = new File([new Uint8Array([104, 105])], "server.pem");
    Object.defineProperty(input, "files", { value: [file] });
    await act(async () => {
      input?.dispatchEvent(new Event("change", { bubbles: true }));
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
    const path = openDialog()?.querySelector<HTMLInputElement>("input");
    expect(path?.value).toBe("server.pem");
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")?.set;
      setter?.call(path, "certs/server.pem");
      path?.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await act(async () => {
      const dialog = openDialog();
      if (dialog) queryButton("Add", dialog)?.click();
    });
    expect(mocked.AddFile).toHaveBeenCalledWith("/repo", target, "certs/server.pem", "aGk=");
  });

  it("stops sharing a file after confirmation", async () => {
    mocked.FileStatus.mockResolvedValue({
      environment: "default",
      output: ".env",
      set_aside: [],
      files: [{ path: ".env", state: FileCondition.FileSynced, pushable: false }],
    });
    await renderPanel();
    await act(async () => queryButton("Stop sharing .env")?.click());
    expect(openDialog()?.textContent).toContain("The copy in this folder stays");
    await act(async () => {
      const dialog = openDialog();
      if (dialog) queryButton("Stop sharing", dialog)?.click();
    });
    expect(mocked.RemoveFiles).toHaveBeenCalledWith("/repo", target, [".env"]);
  });
});

describe("set-aside changes", () => {
  it("says whose change was set aside and by whom, until dismissed", async () => {
    mocked.FileStatus.mockResolvedValue({
      environment: "default",
      output: ".env",
      files: [],
      set_aside: [
        {
          revision: "sha384:abc",
          timestamp: "2026-12-01T10:00:00Z",
          author: "bob-laptop",
          by: "alice-desktop",
        },
      ],
    });
    await renderPanel();
    expect(container.textContent).toContain("A change bob-laptop wrote on");
    expect(container.textContent).toContain("set aside when alice-desktop took away");
    await act(async () => queryButton("Close")?.click());
    expect(container.textContent).not.toContain("bob-laptop");
  });
});
