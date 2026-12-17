import { act } from "react";
import { expect, it, vi } from "vite-plus/test";
import { createAppError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { m } from "../../paraglide/messages";
import {
  labelledInput,
  openDialog,
  queryButton,
  renderAndSettle,
  setupDom,
  settle,
  typeInto,
} from "../../test/dom";
import { defined } from "../../test/must";
import { ArtifactHistory } from "./artifact-history";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
setupDom();
const id = "1".repeat(32);
const other = "2".repeat(32);

async function click(button: HTMLButtonElement | null) {
  await act(async () => defined(button).click());
  await settle();
}

async function mount() {
  await renderAndSettle(
    <ArtifactHistory
      path="/workspace"
      selection="shown"
      files={[{ id, path: ".env", candidates: [], versions: 1, state: "remote" }]}
    />,
  );
  await click(queryButton(m.artifact_historyTitle()));
}

async function show(item: string) {
  typeInto(labelledInput(m.artifact_historyId()), item);
  await click(queryButton(m.artifact_historyShow()));
}

it("renders the Go result in its logical order with pending and deletion labels", async () => {
  vi.mocked(backend.GetArtifactHistory).mockResolvedValueOnce({
    id,
    pending: 2,
    versions: [
      { commit: "deleted", deleted: true, current: true },
      { commit: "live", name: ".env", deleted: false, current: true },
      { commit: "parent", name: ".env", deleted: false, current: false },
    ],
  });
  await mount();
  const dialog = defined(openDialog());
  const picker = defined(dialog.querySelector("select"));
  act(() => {
    picker.value = id;
    picker.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await click(queryButton(m.artifact_historyShow()));
  expect(backend.GetArtifactHistory).toHaveBeenLastCalledWith("/workspace", "shown", id);
  expect(dialog.textContent).toContain(m.artifact_historyPending({ count: 2 }));
  expect(Array.from(dialog.querySelectorAll("li"), (row) => row.textContent)).toEqual([
    m.artifact_historyCurrentDeletion() + "deleted",
    m.artifact_historyLive() + ".envlive",
    m.artifact_historyEarlier() + ".envparent",
  ]);
});

it("distinguishes denied history and an empty result and retries the same ID", async () => {
  vi.mocked(backend.GetArtifactHistory)
    .mockRejectedValueOnce(createAppError("conflict"))
    .mockResolvedValueOnce({ id: other, pending: 0, versions: [] });
  await mount();
  await show(other);
  expect(defined(openDialog()).textContent).not.toContain(m.artifact_historyEmpty());
  await click(queryButton(m.artifact_historyRetry()));
  expect(backend.GetArtifactHistory).toHaveBeenLastCalledWith("/workspace", "shown", other);
  expect(defined(openDialog()).textContent).toContain(m.artifact_historyEmpty());
});

it("drops an older response after changing the selection", async () => {
  type Result = Awaited<ReturnType<typeof backend.GetArtifactHistory>>;
  const late: { resolve?: (data: Result) => void } = {};
  const pending = new Promise<Result>((resolve) => {
    late.resolve = resolve;
  });
  vi.mocked(backend.GetArtifactHistory)
    .mockReturnValueOnce(pending)
    .mockResolvedValueOnce({ id: other, pending: 0, versions: [] });
  await mount();
  await show(id);
  expect(defined(openDialog()).textContent).toContain(m.artifact_historyLoading());
  await show(other);
  await act(async () =>
    defined(late.resolve)({
      id,
      pending: 0,
      versions: [{ commit: "previous", name: "do-not-show", deleted: false, current: true }],
    }),
  );
  await settle();
  expect(defined(openDialog()).textContent).toContain(m.artifact_historyEmpty());
  expect(defined(openDialog()).textContent).not.toContain("do-not-show");
});

it("shows more rows without refetching history", async () => {
  vi.mocked(backend.GetArtifactHistory)
    .mockClear()
    .mockResolvedValueOnce({
      id,
      pending: 0,
      versions: Array.from({ length: 55 }, (_, i) => ({
        commit: String(i),
        deleted: false,
        current: i === 0,
      })),
    });
  await mount();
  await show(id);
  const dialog = defined(openDialog());
  expect(dialog.querySelectorAll("li")).toHaveLength(50);
  await click(queryButton(m.artifact_historyMore({ count: 5 })));
  expect(dialog.querySelectorAll("li")).toHaveLength(55);
  expect(backend.GetArtifactHistory).toHaveBeenCalledTimes(1);
});

it("distinguishes same-name files before choosing either history", async () => {
  vi.mocked(backend.GetArtifactHistory).mockImplementation(async (_path, _selection, item) => ({
    id: item,
    pending: 0,
    versions: [],
  }));
  await renderAndSettle(
    <ArtifactHistory
      path="/workspace"
      selection="shown"
      files={[
        { id, path: ".env", candidates: [], versions: 1, state: "remote" },
        { id: other, path: ".ENV", candidates: [], versions: 1, state: "remote" },
      ]}
    />,
  );
  await click(queryButton(m.artifact_historyTitle()));
  const picker = defined(defined(openDialog()).querySelector("select"));
  expect(Array.from(picker.options, (row) => row.textContent)).toContain(
    m.artifact_historyDuplicateFile({ path: ".env", id }),
  );
  expect(Array.from(picker.options, (row) => row.textContent)).toContain(
    m.artifact_historyDuplicateFile({ path: ".ENV", id: other }),
  );
  for (const item of [id, other]) {
    act(() => {
      picker.value = item;
      picker.dispatchEvent(new Event("change", { bubbles: true }));
    });
    await click(queryButton(m.artifact_historyShow()));
    expect(backend.GetArtifactHistory).toHaveBeenLastCalledWith("/workspace", "shown", item);
  }
});
