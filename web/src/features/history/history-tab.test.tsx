import { act } from "react";
import { describe, expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import { createAppError } from "../../lib/app-error";
import { container, queryButton, renderAndSettle, root, settle, setupDom } from "../../test/dom";
import { defined, nth } from "../../test/must";
import { testWorkspace } from "../../test/workspace";
import { HistoryTab } from "./history-tab";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));

setupDom();

const mocked = vi.mocked(backend);
const environments = [
  { name: "default", current: true },
  { name: "staging", current: false },
];
const entries = [1, 2, 3].map((index) => ({
  index,
  timestamp: `2026-10-0${index}T00:00:00Z`,
  tag: `tag-${index}`,
  author: "alice",
}));

describe("HistoryTab", () => {
  it("lists the current environment's revisions newest first", async () => {
    mocked.ListHistory.mockResolvedValue(entries);
    await renderAndSettle(
      <HistoryTab repoPath="/workspace" workspace={testWorkspace(environments)} />,
    );

    expect(mocked.ListHistory).toHaveBeenCalledWith("default");
    expect(container.querySelectorAll('[data-testid="history-revision"]')).toHaveLength(3);
    const text = container.textContent;
    expect(text.indexOf("Revision 3")).toBeLessThan(text.indexOf("Revision 1"));
    // The latest revision is what the environment holds; only older ones restore.
    expect(queryButton("Restore: Revision 3")).toBeNull();
    expect(queryButton("Restore: Revision 1")).not.toBeNull();
  });

  it("lists the values a device that lost access could read when asked", async () => {
    mocked.ListHistory.mockResolvedValue(entries);
    mocked.ExposedValues.mockResolvedValueOnce([]).mockResolvedValueOnce([
      {
        file: ".env",
        variable: "API_KEY",
        devices: [{ device_id: "d1", fingerprint: "aaaa-bbbb", name: "bob-laptop", member: false }],
      },
      {
        file: "certs/ca.pem",
        devices: [{ device_id: "d2", fingerprint: "cccc-dddd", member: true }],
      },
    ]);
    await renderAndSettle(
      <HistoryTab repoPath="/workspace" workspace={testWorkspace(environments)} />,
    );
    // Reading the whole history waits for the button.
    expect(mocked.ExposedValues).not.toHaveBeenCalled();

    await act(async () => queryButton("Check")?.click());
    await settle();
    expect(mocked.ExposedValues).toHaveBeenCalledWith("default");
    expect(container.querySelector('[data-testid="exposed-none"]')).not.toBeNull();

    await act(async () => queryButton("Check")?.click());
    await settle();
    const list = container.querySelector('[data-testid="exposed-values"]')?.textContent ?? "";
    expect(list).toContain(".env  API_KEY");
    expect(list).toContain("bob-laptop aaaa-bbbb (removed)");
    expect(list).toContain("certs/ca.pem");
    expect(list).toContain("cccc-dddd (may no longer read)");
  });

  it("renders a single revision without restore or comparison controls", async () => {
    mocked.ListHistory.mockResolvedValue(entries.slice(0, 1));
    await renderAndSettle(
      <HistoryTab repoPath="/workspace" workspace={testWorkspace(environments)} />,
    );

    expect(container.querySelectorAll('[data-testid="history-revision"]')).toHaveLength(1);
    expect(container.querySelectorAll("select")).toHaveLength(1); // Environment selector only.
    expect(queryButton("Restore: Revision 1")).toBeNull();
    expect(queryButton("Compare")).toBeNull();
  });

  it("compares the two latest revisions by default", async () => {
    mocked.ListHistory.mockResolvedValue(entries);
    mocked.DiffHistory.mockResolvedValueOnce({ added: ["NEW"], removed: ["OLD"], modified: [] });
    await renderAndSettle(
      <HistoryTab repoPath="/workspace" workspace={testWorkspace(environments)} />,
    );

    await act(async () => queryButton("Compare")?.click());
    await settle();

    expect(mocked.DiffHistory).toHaveBeenCalledWith("default", 2, 3);
    expect(container.textContent).toContain("+ NEW");
    expect(container.textContent).toContain("- OLD");
  });

  it("restores a revision and reloads history and secrets", async () => {
    mocked.ListHistory.mockResolvedValue(entries);
    const workspace = testWorkspace(environments);
    await renderAndSettle(<HistoryTab repoPath="/workspace" workspace={workspace} />);
    mocked.ListHistory.mockClear();

    await act(async () => queryButton("Restore: Revision 1")?.click());
    await settle();

    expect(mocked.RestoreHistory).toHaveBeenCalledWith(
      "/workspace",
      { workspace_id: workspace.workspaceID, environment: "default", incarnation: "" },
      "tag-1",
    );
    expect(mocked.ListHistory).toHaveBeenCalledWith("default");
    expect(workspace.refresh).toHaveBeenCalled();
    expect(container.textContent).toContain("Restored revision 1");
  });

  it("loads another environment's history when picked", async () => {
    mocked.ListHistory.mockResolvedValue([]);
    await renderAndSettle(
      <HistoryTab repoPath="/workspace" workspace={testWorkspace(environments)} />,
    );
    const select = defined(container.querySelector("select"));

    await act(async () => {
      select.value = "staging";
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await settle();

    expect(mocked.ListHistory).toHaveBeenLastCalledWith("staging");
    expect(container.textContent).toContain("No revisions changed this environment yet.");
  });

  it("drops compacted history after a restore conflict", async () => {
    mocked.ListHistory.mockResolvedValueOnce(entries).mockResolvedValueOnce([
      { ...nth(entries, 2), index: 1 },
    ]);
    mocked.RestoreHistory.mockRejectedValueOnce(createAppError("conflict"));
    await renderAndSettle(
      <HistoryTab repoPath="/workspace" workspace={testWorkspace(environments)} />,
    );

    await act(async () => queryButton("Restore: Revision 1")?.click());
    await settle();
    expect(mocked.ListHistory).toHaveBeenLastCalledWith("default");
    expect(queryButton("Restore: Revision 1")).toBeNull();
    expect(container.textContent).toContain("Revision 1");
    expect(container.textContent).toContain("Latest");
    expect(container.textContent).not.toContain("Revision 3");
    expect(container.textContent).toContain("The environment changed remotely");
  });

  it("refreshes the target before restoring history in a recreated environment", async () => {
    const initial = testWorkspace([{ name: "default", current: true, incarnation: "old" }]);
    const recreated = testWorkspace([{ name: "default", current: true, incarnation: "new" }]);
    mocked.ListHistory.mockResolvedValue(entries);
    mocked.RestoreHistory.mockRejectedValueOnce(createAppError("conflict"));
    initial.refresh = vi.fn(async () => {
      root.render(<HistoryTab repoPath="/workspace" workspace={recreated} />);
    });
    await renderAndSettle(<HistoryTab repoPath="/workspace" workspace={initial} />);
    await act(async () => queryButton("Restore: Revision 1")?.click());
    await settle();
    expect(initial.refresh).toHaveBeenCalledTimes(1);

    await act(async () => queryButton("Restore: Revision 1")?.click());
    expect(mocked.RestoreHistory).toHaveBeenLastCalledWith(
      "/workspace",
      { workspace_id: recreated.workspaceID, environment: "default", incarnation: "new" },
      "tag-1",
    );
  });

  it("drops the previous environment's revisions while the next one loads", async () => {
    mocked.ListHistory.mockResolvedValueOnce(entries);
    await renderAndSettle(
      <HistoryTab repoPath="/workspace" workspace={testWorkspace(environments)} />,
    );
    mocked.ListHistory.mockReturnValueOnce(new Promise(() => {}));
    const select = defined(container.querySelector("select"));

    await act(async () => {
      select.value = "staging";
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });

    expect(queryButton("Restore: Revision 1")).toBeNull();
  });

  it("keeps the selected history when a restore in the previous environment finishes", async () => {
    mocked.ListHistory.mockImplementation(async (env) =>
      env === "default" ? entries : entries.slice(0, 2),
    );
    let finishRestore!: () => void;
    mocked.RestoreHistory.mockReturnValueOnce(
      new Promise<void>((resolve) => {
        finishRestore = resolve;
      }),
    );
    await renderAndSettle(
      <HistoryTab repoPath="/workspace" workspace={testWorkspace(environments)} />,
    );
    await act(async () => queryButton("Restore: Revision 1")?.click());
    const select = defined(container.querySelector("select"));
    await act(async () => {
      select.value = "staging";
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await act(async () => finishRestore());
    await settle();
    expect(select.value).toBe("staging");
    expect(mocked.ListHistory).toHaveBeenLastCalledWith("staging");
    expect(container.textContent).not.toContain("Revision 3");
  });
});
