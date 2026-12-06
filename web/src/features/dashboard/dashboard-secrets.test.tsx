import { act } from "react";
import { beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { AppError, createAppError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { FileCondition } from "../../lib/types";
import {
  container,
  labelledInput,
  openDialog,
  queryButton,
  queryInput,
  settle,
  setupDom,
  typeInto,
} from "../../test/dom";
import { renderDashboard, snapshot } from "../../test/dashboard";

/** The add button of the variable form, not the files panel's "Add file". */
function addVariableButton() {
  const form = labelledInput("Key")?.closest("form");
  return form ? queryButton("Add", form) : null;
}

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
vi.mock("../../lib/platform", () => ({
  openURL: vi.fn(),
  onProgress: () => () => {},
}));

setupDom();

const mocked = vi.mocked(backend);

describe("Dashboard secrets and files", () => {
  beforeEach(() => {
    mocked.GetWorkspace.mockResolvedValue(snapshot);
  });

  it("adds a secret on Enter and clears the form", async () => {
    await renderDashboard();
    const key = labelledInput("Key");
    typeInto(key, "NEW");
    typeInto(labelledInput("Value"), "v");
    vi.useFakeTimers();
    await act(async () => {
      key?.form?.requestSubmit();
      await vi.advanceTimersByTimeAsync(1000);
    });
    expect(mocked.AddVariable).toHaveBeenCalledWith(
      "/a",
      { workspace_id: "workspace-a", environment: "default", incarnation: "" },
      ".env",
      "NEW",
      "v",
    );
    expect(key?.value).toBe("");
  });

  // A save names the repository and environment lineage the screen showed, so
  // the backend can refuse it after a switch or a re-created environment.
  it("saves and deletes in the repository and environment it shows", async () => {
    mocked.GetWorkspace.mockResolvedValue({
      ...snapshot,
      environments: [{ name: "default", current: true, incarnation: "inc-a" }],
    });
    await renderDashboard();
    const target = { workspace_id: "workspace-a", environment: "default", incarnation: "inc-a" };
    typeInto(queryInput("value"), "changed");
    await act(async () => queryButton("Save")?.click());
    expect(mocked.EditVariable).toHaveBeenCalledWith("/a", target, ".env", "KEY", "changed");
    await act(async () => queryButton("Delete")?.click());
    await act(async () => queryButton("Delete", openDialog() ?? container)?.click());
    await settle();
    expect(mocked.DeleteVariable).toHaveBeenCalledWith("/a", target, ".env", "KEY");
  });

  it("reloads the workspace when a save is refused because the screen changed", async () => {
    await renderDashboard();
    const loads = mocked.GetWorkspace.mock.calls.length;
    mocked.EditVariable.mockRejectedValueOnce(createAppError("conflict"));
    typeInto(queryInput("value"), "draft");
    await act(async () => queryButton("Save")?.click());
    await settle();
    expect(mocked.GetWorkspace.mock.calls.length).toBeGreaterThan(loads);
    expect(container.textContent).toContain("Try again");
  });

  // Any key-value file can be picked; its variables show and change by its path.
  it("edits the variables of the key-value file picked", async () => {
    mocked.GetWorkspace.mockResolvedValue({
      ...snapshot,
      variables: {
        environment: "default",
        output: ".env",
        files: [
          { path: ".env", variables: [{ key: "KEY", value: "value" }] },
          { path: "config/app.env", variables: [{ key: "PORT", value: "8080" }] },
        ],
      },
    });
    mocked.AddVariable.mockClear();
    await renderDashboard();
    const select = container.querySelector<HTMLSelectElement>("#variable-file-select");
    expect(select?.value).toBe(".env");
    await act(async () => {
      if (!select) return;
      select.value = "config/app.env";
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
    const list = container.querySelector('[data-testid="secret-list"]');
    expect(list?.getAttribute("data-file")).toBe("config/app.env");
    expect(list?.textContent).toContain("PORT");
    expect(list?.textContent).not.toContain("KEY");
    typeInto(labelledInput("Key"), "HOST");
    await act(async () => addVariableButton()?.click());
    await settle();
    expect(mocked.AddVariable).toHaveBeenCalledWith(
      "/a",
      { workspace_id: "workspace-a", environment: "default", incarnation: "" },
      "config/app.env",
      "HOST",
      "",
    );
  });

  it("shows a workspace that cannot load as a display error", async () => {
    mocked.GetWorkspace.mockRejectedValueOnce(new Error("token=secret"));
    await renderDashboard();
    expect(container.textContent).toContain("An unexpected error occurred");
    expect(container.textContent).not.toContain("token=secret");
  });

  it("trims duplicate keys before validation and does not call the backend", async () => {
    mocked.AddVariable.mockClear();
    await renderDashboard();

    typeInto(labelledInput("Key"), " KEY ");
    act(() => addVariableButton()?.click());

    expect(mocked.AddVariable).not.toHaveBeenCalled();
    expect(container.textContent).toContain('Variable "KEY" already exists.');
  });

  it("asks for a value when concurrent edits conflict, then shows the resolved secrets", async () => {
    const set = {
      environment: "default",
      id: "c1",
      heads: ["h1", "h2"],
      conflicts: [
        {
          key: "KEY",
          path: ".env",
          name: "KEY",
          candidates: [
            { value: "alice", deleted: false },
            { value: "bob", deleted: false },
          ],
        },
      ],
    };
    mocked.GetWorkspace.mockResolvedValueOnce({
      ...snapshot,
      variables: { environment: "default", output: ".env", files: [] },
      conflicts: set,
    });
    mocked.ResolveConflicts.mockResolvedValueOnce(undefined);
    await renderDashboard();

    expect(container.textContent).toContain("Choose a value");
    expect(container.querySelector('[data-testid="secret-list"]')).toBeNull();
    expect(container.textContent).not.toContain("Secrets changed");
    const bob = container.querySelectorAll<HTMLInputElement>('[data-conflict-key="KEY"] input')[1];
    act(() => bob?.click());
    await act(async () => {
      queryButton("Use these values")?.click();
      for (let i = 0; i < 6; i++) await Promise.resolve();
    });

    expect(mocked.ResolveConflicts).toHaveBeenCalledWith(
      "default",
      ["h1", "h2"],
      [{ key: "KEY", value: "bob", delete: false }],
    );
    expect(container.textContent).not.toContain("Choose a value");
    expect(
      container.querySelector('[data-testid="secret-list"][data-environment="default"]'),
    ).not.toBeNull();
    expect(container.querySelector('input[aria-label="Value: KEY"]')).not.toBeNull();
  });

  it("lists the files and sends the changed ones, keeping mine on a conflict", async () => {
    mocked.FileStatus.mockResolvedValue({
      environment: "default",
      output: ".env",
      set_aside: [],
      files: [
        { path: ".env", state: FileCondition.FileSynced, pushable: false },
        { path: "certs/server.pem", state: FileCondition.FileChanged, pushable: true },
      ],
    });
    mocked.PushFiles.mockReset();
    mocked.PushFiles.mockRejectedValueOnce(
      new AppError({ code: "file_conflict", params: { paths: "certs/server.pem" } }),
    ).mockResolvedValueOnce({
      pushed: ["certs/server.pem"],
      merged: [],
      unmerged: [],
      updated: false,
      warnings: [],
    });
    await renderDashboard();
    await settle();
    expect(container.querySelector('[data-testid="file-list"]')?.textContent).toContain(
      "Changed here: send it",
    );
    vi.useFakeTimers();
    await act(async () => {
      queryButton("Send changes (1)")?.click();
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(mocked.PushFiles).toHaveBeenLastCalledWith(
      "/a",
      expect.objectContaining({ environment: "default" }),
      ["certs/server.pem"],
      false,
    );
    expect(container.textContent).toContain("Nothing was sent");
    await act(async () => {
      queryButton("Keep my version")?.click();
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(mocked.PushFiles).toHaveBeenLastCalledWith(
      "/a",
      expect.objectContaining({ environment: "default" }),
      ["certs/server.pem"],
      true,
    );
    expect(container.textContent).toContain("Sent: certs/server.pem");
  });

  it("saves files at new paths only after the user agrees", async () => {
    mocked.PullFiles.mockReset();
    mocked.PullFiles.mockResolvedValueOnce({
      output: ".env",
      count: 1,
      files: { written: [], pending: ["certs/server.pem"], blocked: [], removed: [], warnings: [] },
    }).mockResolvedValueOnce({
      output: ".env",
      count: 1,
      files: { written: ["certs/server.pem"], pending: [], blocked: [], removed: [], warnings: [] },
    });
    await renderDashboard();
    vi.useFakeTimers();
    await act(async () => {
      queryButton("Receive")?.click();
      await vi.advanceTimersByTimeAsync(3000);
    });
    expect(mocked.PullFiles).toHaveBeenLastCalledWith("default", false, [], []);
    expect(container.textContent).toContain("has not saved before: certs/server.pem");

    await act(async () => {
      queryButton("Save these files")?.click();
      await vi.advanceTimersByTimeAsync(3000);
    });
    expect(mocked.PullFiles).toHaveBeenLastCalledWith("default", false, ["certs/server.pem"], []);
    expect(container.textContent).toContain("Saved files: certs/server.pem");
  });

  it("lets the user choose an environment before offering secret actions", async () => {
    mocked.GetWorkspace.mockResolvedValueOnce({
      ...snapshot,
      environments: [{ name: "staging", current: false }],
      variables: { environment: "", output: "", files: [] },
    });
    mocked.GetWorkspace.mockResolvedValueOnce({
      ...snapshot,
      environments: [{ name: "staging", current: true }],
      variables: { ...snapshot.variables, environment: "staging" },
    });
    await renderDashboard();
    expect(labelledInput("Key")).toBeNull();
    expect(queryButton("Receive")).toHaveProperty("disabled", true);

    const selector = container.querySelector<HTMLButtonElement>(
      'button[aria-label^="Current environment"]',
    );
    expect(selector).not.toBeNull();
    await act(async () => selector?.click());
    const staging = queryButton("staging");
    expect(staging).not.toBeNull();
    await act(async () => staging?.click());
    await settle();

    expect(mocked.SwitchEnvironment).toHaveBeenLastCalledWith("staging");
    expect(labelledInput("Key")).not.toBeNull();
    expect(queryButton("Receive")).toHaveProperty("disabled", false);
  });

  it("keeps the secret rows mounted while a refresh runs", async () => {
    await renderDashboard();
    const row = container.querySelector('input[aria-label="Value: KEY"]');
    expect(row).not.toBeNull();

    mocked.PullFiles.mockResolvedValueOnce({
      output: ".env",
      count: 1,
      files: { written: [], pending: [], blocked: [], removed: [], warnings: [] },
    });
    mocked.GetWorkspace.mockClear();
    mocked.GetWorkspace.mockImplementationOnce(() => new Promise(() => {}));
    await act(async () => queryButton("Receive")?.click());
    await settle();
    expect(mocked.GetWorkspace).toHaveBeenCalledTimes(1);

    expect(container.querySelector('input[aria-label="Value: KEY"]')).toBe(row);
  });

  it("keeps secrets matched to the selected environment after an earlier pull completes", async () => {
    let current = "default";
    mocked.GetWorkspace.mockImplementation(async () => ({
      ...snapshot,
      environments: ["default", "staging"].map((name) => ({ name, current: name === current })),
      variables: {
        environment: current,
        output: ".env",
        files: [
          {
            path: ".env",
            variables: [{ key: current === "staging" ? "STAGING_KEY" : "DEFAULT_KEY", value: "v" }],
          },
        ],
      },
    }));
    mocked.SwitchEnvironment.mockImplementation(async (environment) => {
      current = environment;
    });
    let finishPull!: () => void;
    mocked.PullFiles.mockImplementationOnce(async () => {
      await new Promise<void>((resolve) => {
        finishPull = resolve;
      });
      return {
        output: ".env",
        count: 1,
        files: { written: [], pending: [], blocked: [], removed: [], warnings: [] },
      };
    });
    await renderDashboard();
    await act(async () => queryButton("Receive")?.click());
    await act(async () =>
      container
        .querySelector<HTMLButtonElement>('button[aria-label^="Current environment"]')
        ?.click(),
    );
    await act(async () => queryButton("staging")?.click());
    await settle();
    expect(container.textContent).toContain("STAGING_KEY");
    expect(finishPull).toBeTypeOf("function");
    await act(async () => finishPull());
    await settle();
    expect(mocked.GetWorkspace).toHaveBeenLastCalledWith("/a");
    expect(container.textContent).toContain("STAGING_KEY");
    expect(container.textContent).not.toContain("DEFAULT_KEY");
  });
});
