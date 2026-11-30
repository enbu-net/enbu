import { beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { act } from "react-dom/test-utils";
import { AppError, createAppError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { openURL } from "../../lib/platform";
import type { RepoInfo } from "../../lib/types";
import {
  container,
  labelledInput,
  openDialog,
  queryButton,
  queryInput,
  root,
  settle,
  setupDom,
  typeInto,
} from "../../test/dom";
import { Dashboard } from "./dashboard";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
vi.mock("../../lib/platform", () => ({
  openURL: vi.fn(),
  onProgress: () => () => {},
}));

setupDom();

const mocked = vi.mocked(backend);

const repo = (overrides: Partial<RepoInfo> = {}): RepoInfo => ({
  path: "/a",
  owner: "acme",
  repo: "a",
  initialized: true,
  has_remote: true,
  storage_configured: true,
  ...overrides,
});

async function renderDashboard(info = repo()) {
  await act(async () => {
    root.render(
      <>
        <Dashboard repo={info} />
      </>,
    );
  });
  await settle();
}

const snapshot = {
  workspace_id: "workspace-a",
  environments: [{ name: "default", current: true }],
  hidden_environments: 0,
  secrets: { environment: "default", secrets: [{ key: "KEY", value: "value" }] },
  conflicts: null,
};

describe("Dashboard", () => {
  beforeEach(() => {
    mocked.GetWorkspace.mockResolvedValue(snapshot);
  });

  it("opens the GitHub repository from its title", async () => {
    await renderDashboard();
    expect(container.querySelector("h1")?.textContent).toContain("acme/a");
    act(() => queryButton("acme/a")?.click());
    expect(openURL).toHaveBeenCalledWith("https://github.com/acme/a");
  });

  it("hides a revealed value when switching to another environment with the same key", async () => {
    let current = "development";
    mocked.GetWorkspace.mockImplementation(async () => ({
      ...snapshot,
      environments: [
        { name: "development", current: current === "development" },
        { name: "staging", current: current === "staging" },
      ],
      secrets: {
        environment: current,
        secrets: [{ key: "KEY", value: `${current}-value` }],
      },
    }));
    mocked.SwitchEnvironment.mockImplementation(async (env) => {
      current = env;
    });
    await renderDashboard();

    act(() => queryButton("Show value")?.click());
    expect(
      container.querySelector<HTMLTextAreaElement>('textarea[aria-label="Value: KEY"]')?.value,
    ).toBe("development-value");

    await act(async () => {
      document
        .querySelector<HTMLButtonElement>('button[aria-label^="Current environment"]')
        ?.click();
      await Promise.resolve();
    });
    await act(async () => {
      document.querySelector<HTMLButtonElement>('button[aria-label="staging"]')?.click();
      await Promise.resolve();
    });
    await settle();

    expect(mocked.SwitchEnvironment).toHaveBeenCalledWith("staging");
    expect(container.querySelector<HTMLInputElement>('input[aria-label="Value: KEY"]')?.value).toBe(
      "staging-value",
    );
    expect(container.querySelector<HTMLInputElement>('input[aria-label="Value: KEY"]')?.type).toBe(
      "password",
    );

    act(() => queryButton("Show value")?.click());
    await act(async () => {
      document
        .querySelector<HTMLButtonElement>('button[aria-label^="Current environment"]')
        ?.click();
      await Promise.resolve();
    });
    await act(async () => {
      document.querySelector<HTMLButtonElement>('button[aria-label="development"]')?.click();
      await Promise.resolve();
    });
    await settle();

    expect(container.querySelector<HTMLInputElement>('input[aria-label="Value: KEY"]')?.type).toBe(
      "password",
    );
  });

  it("names a repository without a GitHub remote by its folder", async () => {
    await renderDashboard(repo({ path: "/work/s3-team", owner: "", repo: "" }));
    expect(container.querySelector("h1")?.textContent).toBe("s3-team");
  });

  it("marks an empty secret list with the environment that finished loading", async () => {
    mocked.GetWorkspace.mockResolvedValueOnce({
      ...snapshot,
      secrets: { environment: "default", secrets: [] },
    });
    await renderDashboard();

    const list = container.querySelector('[data-testid="secret-list"]');
    expect(list?.getAttribute("data-environment")).toBe("default");
    expect(list?.textContent).toContain("No secrets yet.");
  });

  it("waits for approval and opens by itself once approved", async () => {
    mocked.GetWorkspace.mockRejectedValueOnce(
      createAppError("not_member", { fingerprint: "1234-5678" }),
    );
    vi.useFakeTimers();
    try {
      await renderDashboard();
      expect(container.textContent).toContain("Waiting for approval");
      expect(container.textContent).toContain("1234-5678");
      expect(container.querySelector('[role="tab"]')).toBeNull();
      await act(async () => {
        await vi.advanceTimersByTimeAsync(5000);
      });
    } finally {
      vi.useRealTimers();
    }
    await settle();
    expect(container.textContent).not.toContain("Waiting for approval");
    expect(container.querySelector('[role="tab"]')).toBeTruthy();
  });

  it("keeps waiting when a check fails for another reason, one check at a time", async () => {
    mocked.GetWorkspace.mockRejectedValueOnce(
      createAppError("not_member", { fingerprint: "1234-5678" }),
    ).mockRejectedValueOnce(createAppError("unavailable"));
    vi.useFakeTimers();
    try {
      await renderDashboard();
      await act(async () => {
        await vi.advanceTimersByTimeAsync(5000);
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(container.textContent).toContain("Waiting for approval");
      expect(container.textContent).toContain("1234-5678");
      expect(container.textContent).toContain("The required service is unavailable.");
      expect(mocked.GetWorkspace).toHaveBeenCalledTimes(2);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(5000);
      });
    } finally {
      vi.useRealTimers();
    }
    await settle();
    expect(mocked.GetWorkspace).toHaveBeenCalledTimes(3);
    expect(container.textContent).not.toContain("Waiting for approval");
  });

  it("never starts a second check while a slow one is still running", async () => {
    let answer: (snapshot: Awaited<ReturnType<typeof mocked.GetWorkspace>>) => void = () => {};
    const snapshot = await mocked.GetWorkspace("");
    mocked.GetWorkspace.mockClear();
    mocked.GetWorkspace.mockRejectedValueOnce(
      createAppError("not_member", { fingerprint: "1234-5678" }),
    ).mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          answer = resolve;
        }),
    );
    vi.useFakeTimers();
    try {
      await renderDashboard();
      for (let i = 0; i < 4; i++) {
        await act(async () => {
          await vi.advanceTimersByTimeAsync(5000);
        });
      }
      expect(mocked.GetWorkspace).toHaveBeenCalledTimes(2);
      expect(container.textContent).toContain("Waiting for approval");
      await act(async () => {
        answer(snapshot);
        await vi.advanceTimersByTimeAsync(0);
      });
    } finally {
      vi.useRealTimers();
    }
    await settle();
    expect(mocked.GetWorkspace).toHaveBeenCalledTimes(2);
    expect(container.textContent).not.toContain("Waiting for approval");
  });

  it("tells an admin that devices wait to join and opens the member list", async () => {
    const admin = {
      device_id: "admin",
      fingerprint: "aaaa",
      name: "",
      algorithm: "p256",
      recipient: "r",
      self: true,
      manages_members: true,
      roles: [],
    };
    mocked.ListMembers.mockResolvedValue([admin]);
    mocked.ListJoinRequests.mockResolvedValue([
      {
        device_id: "new",
        fingerprint: "bbbb",
        name: "sato@pc",
        algorithm: "p256",
        recipient: "r2",
        requested_at: "2026-11-30T00:00:00Z",
      },
    ]);
    await renderDashboard();
    expect(container.textContent).toContain("1 device(s) asked to join.");
    await act(async () => queryButton("Review")?.click());
    await settle();
    expect(
      container.querySelector('[role="tab"][aria-selected="true"]')?.getAttribute("aria-label"),
    ).toBe("Members");
    expect(container.textContent).not.toContain("asked to join.");
    expect(container.textContent).toContain("sato@pc");
  });

  it("does not tell a member who cannot approve", async () => {
    mocked.ListMembers.mockResolvedValue([
      {
        device_id: "me",
        fingerprint: "aaaa",
        name: "",
        algorithm: "p256",
        recipient: "r",
        self: true,
        manages_members: false,
        roles: [],
      },
    ]);
    mocked.ListJoinRequests.mockResolvedValue([
      {
        device_id: "new",
        fingerprint: "bbbb",
        name: "",
        algorithm: "p256",
        recipient: "r2",
        requested_at: "",
      },
    ]);
    await renderDashboard();
    expect(container.textContent).not.toContain("asked to join.");
  });

  it("shows secrets, members and settings, with history folded into secrets", async () => {
    await renderDashboard();
    const tabs = [...container.querySelectorAll('[role="tab"]')].map((tab) =>
      tab.getAttribute("aria-label"),
    );
    expect(tabs).toEqual(["Secrets", "Members", "Settings"]);
    // History loads only once the person opens it.
    const history = container.querySelector("details");
    expect(history?.textContent).toContain("Change history");
    expect(mocked.ListHistory).not.toHaveBeenCalled();
    await act(async () => {
      history!.open = true;
      history!.dispatchEvent(new Event("toggle"));
    });
    await settle();
    expect(mocked.ListHistory).toHaveBeenCalled();
    await act(async () => {
      container.querySelector<HTMLButtonElement>('[role="tab"][aria-label="Settings"]')?.click();
    });
    await settle();
    expect(container.textContent).toContain("Environments");
  });

  it("keeps pending recovery targets when switching dashboard tabs", async () => {
    const member = {
      device_id: "removed",
      fingerprint: "removed-fingerprint",
      name: "",
      algorithm: "p256",
      recipient: "recipient",
      self: false,
      manages_members: false,
      roles: [],
    };
    mocked.ListMembers.mockResolvedValue([
      { ...member, device_id: "admin", self: true, manages_members: true },
    ]);
    // The join request banner and the member list each ask once.
    for (let i = 0; i < 2; i++)
      mocked.ListMembers.mockResolvedValueOnce([
        { ...member, device_id: "admin", self: true, manages_members: true },
        member,
      ]);
    mocked.RemoveMember.mockRejectedValueOnce(
      createAppError("removal_write_race", { targets: "secrets/default sha256:test" }),
    );
    mocked.ReviewRemovedRevision.mockResolvedValue({
      baseline: "sha256:baseline",
      diff: { added: [], modified: [], removed: [] },
      kept: [],
    });
    await renderDashboard();
    async function openTab(name: string) {
      await act(async () => {
        container.querySelector<HTMLButtonElement>(`[role="tab"][aria-label="${name}"]`)?.click();
      });
      await settle();
    }

    await openTab("Members");
    await act(async () => {
      container
        .querySelector<HTMLButtonElement>('button[aria-label="Remove: removed-fingerprint"]')
        ?.click();
    });
    await act(async () => {
      openDialog()?.querySelector<HTMLButtonElement>('button[aria-label^="Remove:"]')?.click();
    });
    expect(queryButton("Review revision")).toBeTruthy();
    await openTab("Secrets");
    await vi.waitFor(() => expect(queryButton("Review revision")).toBeNull());
    await openTab("Members");
    expect(queryButton("Review revision")).toBeTruthy();
    await act(async () => queryButton("Review revision")?.click());
    await act(async () => queryButton("Apply reviewed change")?.click());
    expect(queryButton("Review revision")).toBeNull();
    expect(container.textContent).toContain("Reviewed changes were applied.");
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
    expect(mocked.AddSecret).toHaveBeenCalledWith(
      "/a",
      { workspace_id: "workspace-a", environment: "default", incarnation: "" },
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
    expect(mocked.EditSecret).toHaveBeenCalledWith("/a", target, "KEY", "changed");
    await act(async () => queryButton("Delete")?.click());
    await act(async () => queryButton("Delete", openDialog() ?? container)?.click());
    await settle();
    expect(mocked.DeleteSecret).toHaveBeenCalledWith("/a", target, "KEY");
  });

  it("reloads the workspace when a save is refused because the screen changed", async () => {
    await renderDashboard();
    const loads = mocked.GetWorkspace.mock.calls.length;
    mocked.EditSecret.mockRejectedValueOnce(createAppError("conflict"));
    typeInto(queryInput("value"), "draft");
    await act(async () => queryButton("Save")?.click());
    await settle();
    expect(mocked.GetWorkspace.mock.calls.length).toBeGreaterThan(loads);
    expect(container.textContent).toContain("Try again");
  });

  it("shows a workspace that cannot load as a display error", async () => {
    mocked.GetWorkspace.mockRejectedValueOnce(new Error("token=secret"));
    await renderDashboard();
    expect(container.textContent).toContain("An unexpected error occurred");
    expect(container.textContent).not.toContain("token=secret");
  });

  it("trims duplicate keys before validation and does not call the backend", async () => {
    mocked.AddSecret.mockClear();
    await renderDashboard();

    typeInto(labelledInput("Key"), " KEY ");
    act(() => queryButton("Add")?.click());

    expect(mocked.AddSecret).not.toHaveBeenCalled();
    expect(container.textContent).toContain('Secret "KEY" already exists.');
  });

  it("asks for a value when concurrent edits conflict, then shows the resolved secrets", async () => {
    const set = {
      environment: "default",
      id: "c1",
      heads: ["h1", "h2"],
      conflicts: [
        {
          key: "KEY",
          candidates: [
            { value: "alice", deleted: false },
            { value: "bob", deleted: false },
          ],
        },
      ],
    };
    mocked.GetWorkspace.mockResolvedValueOnce({
      ...snapshot,
      secrets: { environment: "default", secrets: [] },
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
      files: [
        { path: ".env", state: "synced" },
        { path: "certs/server.pem", state: "changed" },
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
    mocked.PullSecrets.mockReset();
    mocked.PullSecrets.mockResolvedValueOnce({
      output: ".env",
      count: 1,
      files: { written: [], pending: ["certs/server.pem"], blocked: [], removed: [] },
    }).mockResolvedValueOnce({
      output: ".env",
      count: 1,
      files: { written: ["certs/server.pem"], pending: [], blocked: [], removed: [] },
    });
    await renderDashboard();
    vi.useFakeTimers();
    await act(async () => {
      queryButton("Pull")?.click();
      await vi.advanceTimersByTimeAsync(3000);
    });
    expect(mocked.PullSecrets).toHaveBeenLastCalledWith("default", false, [], []);
    expect(container.textContent).toContain("has not saved before: certs/server.pem");

    await act(async () => {
      queryButton("Save these files")?.click();
      await vi.advanceTimersByTimeAsync(3000);
    });
    expect(mocked.PullSecrets).toHaveBeenLastCalledWith("default", false, ["certs/server.pem"], []);
    expect(container.textContent).toContain("Saved files: certs/server.pem");
  });

  it("lets the user choose an environment before offering secret actions", async () => {
    mocked.GetWorkspace.mockResolvedValueOnce({
      ...snapshot,
      environments: [{ name: "staging", current: false }],
      secrets: { environment: "", secrets: [] },
    });
    mocked.GetWorkspace.mockResolvedValueOnce({
      ...snapshot,
      environments: [{ name: "staging", current: true }],
      secrets: { ...snapshot.secrets, environment: "staging" },
    });
    await renderDashboard();
    expect(labelledInput("Key")).toBeNull();
    expect(queryButton("Pull")).toHaveProperty("disabled", true);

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
    expect(queryButton("Pull")).toHaveProperty("disabled", false);
  });

  it("keeps the secret rows mounted while a refresh runs", async () => {
    await renderDashboard();
    const row = container.querySelector('input[aria-label="Value: KEY"]');
    expect(row).not.toBeNull();

    mocked.PullSecrets.mockResolvedValueOnce({
      output: ".env",
      count: 1,
      files: { written: [], pending: [], blocked: [], removed: [] },
    });
    mocked.GetWorkspace.mockClear();
    mocked.GetWorkspace.mockImplementationOnce(() => new Promise(() => {}));
    await act(async () => queryButton("Pull")?.click());
    await settle();
    expect(mocked.GetWorkspace).toHaveBeenCalledTimes(1);

    expect(container.querySelector('input[aria-label="Value: KEY"]')).toBe(row);
  });

  it("keeps secrets matched to the selected environment after an earlier pull completes", async () => {
    let current = "default";
    mocked.GetWorkspace.mockImplementation(async () => ({
      ...snapshot,
      environments: ["default", "staging"].map((name) => ({ name, current: name === current })),
      secrets: {
        environment: current,
        secrets: [{ key: current === "staging" ? "STAGING_KEY" : "DEFAULT_KEY", value: "v" }],
      },
    }));
    mocked.SwitchEnvironment.mockImplementation(async (environment) => {
      current = environment;
    });
    let finishPull!: () => void;
    mocked.PullSecrets.mockImplementationOnce(async () => {
      await new Promise<void>((resolve) => {
        finishPull = resolve;
      });
      return {
        output: ".env",
        count: 1,
        files: { written: [], pending: [], blocked: [], removed: [] },
      };
    });
    await renderDashboard();
    await act(async () => queryButton("Pull")?.click());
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
