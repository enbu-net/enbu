import { act } from "react";
import { describe, expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import { createAppError } from "../../lib/app-error";
import {
  container,
  openDialog,
  queryButton,
  queryInput,
  renderAndSettle,
  settle,
  setupDom,
  typeInto,
} from "../../test/dom";
import { testWorkspace } from "../../test/workspace";
import { EnvironmentsTab } from "./environments-tab";
import { defined } from "../../test/must";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));

setupDom();

const mocked = vi.mocked(backend);
const environments = [
  { name: "default", current: true },
  { name: "staging", current: false },
];

describe("EnvironmentsTab", () => {
  it("renames an environment and reloads the workspace", async () => {
    const workspace = testWorkspace(environments);
    await renderAndSettle(<EnvironmentsTab workspace={workspace} />);

    await act(async () => queryButton("Rename: staging")?.click());
    typeInto(queryInput("staging"), "preview");
    const dialog = defined(openDialog());
    await act(async () => queryButton("Rename", dialog)?.click());
    await settle();

    expect(mocked.RenameEnvironment).toHaveBeenCalledWith("staging", "preview");
    expect(workspace.refresh).toHaveBeenCalled();
  });

  it("counts the environments this device may not read", async () => {
    await renderAndSettle(<EnvironmentsTab workspace={testWorkspace(environments)} />);
    expect(container.querySelector('[data-testid="hidden-environments"]')).toBeNull();

    await renderAndSettle(<EnvironmentsTab workspace={testWorkspace(environments, 2)} />);
    expect(container.querySelector('[data-testid="hidden-environments"]')?.textContent).toContain(
      "2 more environment(s) are hidden",
    );
  });

  it("keeps the current environment from being deleted", async () => {
    await renderAndSettle(<EnvironmentsTab workspace={testWorkspace(environments)} />);
    const current = container.querySelector('[data-testid="environment-row"][aria-current="true"]');
    const other = container.querySelector('[data-testid="environment-row"]:not([aria-current])');
    expect(current?.getAttribute("data-environment")).toBe("default");
    expect(other?.getAttribute("data-environment")).toBe("staging");
    expect(queryButton("Delete: default", defined(current))?.disabled).toBe(true);
    expect(queryButton("Delete: staging", defined(other))?.disabled).toBe(false);
  });

  it("deletes without purging and offers to purge the kept revisions", async () => {
    mocked.DeleteEnvironment.mockResolvedValueOnce({ purged: 0, incarnation: "inc-1" });
    mocked.PurgeIncarnation.mockResolvedValueOnce(3);
    await renderAndSettle(<EnvironmentsTab workspace={testWorkspace(environments)} />);

    await act(async () => queryButton("Delete: staging")?.click());
    await act(async () => queryButton("Delete: Delete staging?")?.click());
    await settle();
    expect(mocked.DeleteEnvironment).toHaveBeenCalledWith("staging", false);
    expect(container.textContent).toContain("Its stored revisions remain");

    await act(async () => queryButton("Delete stored revisions")?.click());
    await settle();
    expect(mocked.PurgeIncarnation).toHaveBeenCalledWith("inc-1");
    expect(container.textContent).toContain("Deleted 3 stored revision(s).");
  });

  it("purges with the deletion when asked", async () => {
    mocked.DeleteEnvironment.mockResolvedValueOnce({ purged: 2 });
    await renderAndSettle(<EnvironmentsTab workspace={testWorkspace(environments)} />);

    await act(async () => queryButton("Delete: staging")?.click());
    await act(async () => container.querySelector<HTMLInputElement>("#purge-environment")?.click());
    await act(async () => queryButton("Delete: Delete staging?")?.click());
    await settle();

    expect(mocked.DeleteEnvironment).toHaveBeenCalledWith("staging", true);
    expect(container.textContent).toContain("Deleted 2 stored revision(s).");
  });

  it("offers to finish a purge that stopped after the deletion", async () => {
    mocked.DeleteEnvironment.mockRejectedValueOnce(
      createAppError("purge_incomplete", { name: "staging", incarnation: "inc-3" }),
    );
    mocked.PurgeIncarnation.mockResolvedValueOnce(2);
    await renderAndSettle(<EnvironmentsTab workspace={testWorkspace(environments)} />);

    await act(async () => queryButton("Delete: staging")?.click());
    await act(async () => container.querySelector<HTMLInputElement>("#purge-environment")?.click());
    await act(async () => queryButton("Delete: Delete staging?")?.click());
    await settle();
    expect(container.textContent).toContain(
      '"staging" was deleted, but its stored revisions remain.',
    );

    await act(async () => queryButton("Delete stored revisions")?.click());
    await settle();
    expect(mocked.PurgeIncarnation).toHaveBeenCalledWith("inc-3");
    expect(container.textContent).toContain("Deleted 2 stored revision(s).");
  });

  it("purges an earlier incarnation and keeps the field when it fails", async () => {
    mocked.PurgeIncarnation.mockRejectedValueOnce(createAppError("access_denied"));
    await renderAndSettle(<EnvironmentsTab workspace={testWorkspace(environments)} />);

    typeInto(
      container.querySelector<HTMLInputElement>(
        'input[aria-label="ID of the deleted environment"]',
      ),
      "inc-2",
    );
    await act(async () => queryButton("Delete revisions")?.click());
    await settle();

    expect(mocked.PurgeIncarnation).toHaveBeenCalledWith("inc-2");
    expect(queryInput("inc-2")).not.toBeNull();
    expect(container.textContent).toContain("Access was denied.");
  });
});
