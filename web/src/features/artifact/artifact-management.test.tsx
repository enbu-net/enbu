import { act } from "react";
import { expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import { m } from "../../paraglide/messages";
import { container, queryButton, renderAndSettle, setupDom, settle } from "../../test/dom";
import { defined } from "../../test/must";
import { Artifacts } from "./artifacts";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
setupDom();

it.each([false, true])(
  "requires explicit retry for a saved change (published=%s)",
  async (published) => {
    const empty = { files: [], pending: 0, outbox: 0, recovery: [] };
    const control = "a".repeat(96);
    vi.mocked(backend.GetArtifacts)
      .mockResolvedValueOnce({
        ...empty,
        management: { control, state: published ? "published" : "retryable" },
      })
      .mockResolvedValue(empty);

    await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
    const label = published ? m.artifact_finishManagement() : m.artifact_retryManagement();
    const notice = published ? m.artifact_managementPublished() : m.artifact_managementPending();
    expect(container.textContent).toContain(notice);
    expect(container.textContent).toContain(control);
    expect(backend.RetryArtifactControl).not.toHaveBeenCalled();
    await click(queryButton(label));
    expect(backend.RetryArtifactControl).toHaveBeenCalledExactlyOnceWith("/repo", "shown", control);
    expect(queryButton(label)).toBeNull();
  },
);

it.each([false, true])(
  "shows a stale saved change without allowing retry (fork=%s)",
  async (branches) => {
    const empty = { files: [], pending: 0, outbox: 0, recovery: [] };
    const control = "b".repeat(96);
    vi.mocked(backend.GetArtifacts).mockResolvedValue({
      ...(branches ? fork("left", "right") : empty),
      management: { control, state: "stale" },
    });
    await renderAndSettle(<Artifacts path="/repo" selection="shown" />);
    expect(container.textContent).toContain(m.artifact_managementStale());
    expect(container.textContent).toContain(control);
    expect(queryButton(m.artifact_retryManagement())).toBeNull();
    expect(queryButton(m.artifact_finishManagement())).toBeNull();
    expect(backend.RetryArtifactControl).not.toHaveBeenCalled();
  },
);

function fork(...ids: string[]) {
  return {
    files: [],
    pending: 0,
    outbox: 0,
    recovery: [],
    branches: ids.map((head) => ({
      head,
      policy: head,
      members: ["common", head],
      grants: [],
      bindings: [{ device: head, role: "admin" }],
    })),
  };
}

async function click(button: HTMLElement | null) {
  await act(async () => {
    defined(button).click();
    await settle();
  });
}
