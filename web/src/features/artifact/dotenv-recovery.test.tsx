import { act } from "react";
import { expect, it, vi } from "vite-plus/test";
import { createAppError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { exchangeDotenvDraft } from "../../lib/platform";
import { m } from "../../paraglide/messages";
import {
  container,
  labelledInput,
  queryButton,
  renderAndSettle,
  setupDom,
  settle,
  typeInto,
  unmount,
  withSession,
} from "../../test/dom";
import { defined } from "../../test/must";
import { Artifacts } from "./artifacts";
import { compareEntries, finalEntries, resolveEntries } from "./dotenv-draft";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
vi.mock("../../lib/host", () => ({ host: "vscode" }));
vi.mock("../../lib/platform", () => ({ exchangeDotenvDraft: vi.fn() }));
setupDom();

async function click(label: string) {
  await act(async () => defined(queryButton(label)).click());
  await settle();
}

function choose(label: string) {
  act(() => defined(labelledInput(label)).click());
}

async function openEditor() {
  vi.mocked(backend.GetArtifacts).mockResolvedValue({
    files: [
      { id: "env", path: ".env", mode: "dotenv", state: "unchanged", versions: 1, candidates: [] },
    ],
    recovery: [],
    outbox: 0,
    pending: 0,
  });
  await renderAndSettle(
    withSession(<Artifacts path="/example" selection="selected" />, {
      status: { authenticated: true, workspace_configured: false, username: "fixture" },
    }),
  );
  await click(m.dotenv_edit());
}

it("checks a restored VS Code draft, requires each choice and checks again on a later conflict", async () => {
  let retained = "";
  vi.mocked(exchangeDotenvDraft).mockImplementation(async (_owner, _key, value) => {
    if (value === undefined) return retained;
    retained = value;
    return true;
  });
  const current = [
    { key: "A", value: "on disk" },
    { key: "B", value: "external addition" },
  ];
  vi.mocked(backend.ReadArtifactDotenv)
    .mockResolvedValueOnce({ revision: "old", entries: [{ key: "A", value: "draft value" }] })
    .mockResolvedValueOnce({ revision: "current", entries: current })
    .mockResolvedValueOnce({ revision: "newer", entries: current });
  await openEditor();
  typeInto(labelledInput(m.dotenv_key({ number: 1 })), "RENAMED");
  await settle();
  const originalDraft = retained;
  unmount();
  await openEditor();
  expect(backend.ReadArtifactDotenv).toHaveBeenCalledTimes(2);
  expect(container.textContent).toContain(m.dotenv_draftRecovered());
  expect(defined(queryButton(m.dotenv_save())).disabled).toBe(true);
  await click(m.dotenv_compare());
  expect(container.textContent).not.toContain("on disk");
  expect(container.textContent).not.toContain("draft value");
  await click(m.dotenv_showDifference({ key: "A" }));
  expect(container.textContent).toContain("on disk");
  expect(container.textContent).toContain("draft value");
  expect(container.textContent).not.toContain("external addition");
  await click(m.dotenv_keepEditing());
  expect(retained).toBe(originalDraft);
  expect(defined(labelledInput(m.dotenv_key({ number: 1 }))).value).toBe("RENAMED");
  await click(m.dotenv_compare());
  choose(m.dotenv_fromDraft({ key: "RENAMED" }));
  expect(defined(queryButton(m.dotenv_updateDraft())).disabled).toBe(true);
  choose(m.dotenv_fromFile({ key: "B" }));
  await click(m.dotenv_updateDraft());
  expect(backend.SaveArtifactDotenv).not.toHaveBeenCalled();
  expect(retained).toContain('"revision":"current"');
  vi.mocked(backend.SaveArtifactDotenv).mockRejectedValueOnce(createAppError("dotenv_changed"));
  await click(m.dotenv_save());
  expect(backend.ReadArtifactDotenv).toHaveBeenCalledTimes(3);
  expect(defined(queryButton(m.dotenv_save())).disabled).toBe(true);
  expect(retained).toContain('"revision":"current"');
  await click(m.dotenv_compare());
  choose(m.dotenv_fromDraft({ key: "RENAMED" }));
  await click(m.dotenv_updateDraft());
  await click(m.dotenv_save());
  expect(backend.SaveArtifactDotenv).toHaveBeenLastCalledWith(
    "/example",
    "selected",
    "env",
    ".env",
    "newer",
    [
      { key: "RENAMED", value: "draft value", originalKey: "A" },
      { key: "B", value: "external addition", originalKey: "B" },
    ],
  );
  expect(retained).toBe("");
  expect(backend.PushArtifacts).not.toHaveBeenCalled();
});

it("does not retrieve the draft on a failed eligibility read and requires layout-only approval after retry", async () => {
  const retained = JSON.stringify({
    revision: "old",
    entries: [{ id: 0, key: "KEY", value: "test", exact: false, originalKey: "KEY" }],
  });
  vi.mocked(exchangeDotenvDraft).mockResolvedValue(true).mockResolvedValueOnce(retained);
  vi.mocked(backend.ReadArtifactDotenv)
    .mockRejectedValueOnce(createAppError("dotenv_invalid"))
    .mockResolvedValueOnce({ revision: "layout", entries: [{ key: "KEY", value: "test" }] });
  await openEditor();
  expect(container.textContent).toContain(m.error_dotenv_invalid());
  expect(labelledInput(m.dotenv_key({ number: 1 }))).toBeNull();
  expect(queryButton(m.dotenv_save())).toBeNull();
  expect(exchangeDotenvDraft).not.toHaveBeenCalled();
  await click(m.common_retry());
  expect(defined(queryButton(m.dotenv_save())).disabled).toBe(true);
  await click(m.dotenv_compare());
  expect(container.textContent).toContain(m.dotenv_sameEntries());
  await click(m.dotenv_updateDraft());
  expect(defined(queryButton(m.dotenv_save())).disabled).toBe(false);
  expect(backend.SaveArtifactDotenv).not.toHaveBeenCalled();
});

it("never assigns deleted origins, handles collisions and round-trips exact values", () => {
  const pairs = compareEntries(
    [
      { key: "B", value: "a", originalKey: "A" },
      { key: "A", value: "new" },
      { key: "C", value: "one\r\ntwo\n", originalKey: "C" },
    ],
    [
      { key: "A", value: "original" },
      { key: "B", value: "other" },
    ],
  );
  expect(
    resolveEntries(
      pairs,
      new Map([
        [0, "file"],
        [1, "draft"],
      ]),
    ),
  ).toBe("duplicate");
  expect(
    resolveEntries(
      pairs,
      new Map([
        [0, "draft"],
        [1, "draft"],
        [2, "draft"],
        [3, "file"],
      ]),
    ),
  ).toBe("duplicate");
  const result = resolveEntries(
    pairs,
    new Map([
      [0, "draft"],
      [1, "draft"],
      [2, "draft"],
      [3, "draft"],
    ]),
  );
  expect(Array.isArray(result) && finalEntries(result)).toEqual([
    { key: "B", value: "a", originalKey: "A" },
    { key: "A", value: "new" },
    { key: "C", value: "one\r\ntwo\n" },
  ]);
});

it("keeps save disabled until a recovered revision is verified, then needs no reconciliation when it matches", async () => {
  const entry = { key: "A", value: "draft", originalKey: "A", id: 0, exact: false };
  vi.mocked(exchangeDotenvDraft)
    .mockResolvedValue(true)
    .mockResolvedValueOnce(JSON.stringify({ revision: "same", entries: [entry] }));
  let finish = () => {};
  vi.mocked(backend.ReadArtifactDotenv).mockImplementationOnce(
    () =>
      new Promise((resolve) => {
        finish = () => resolve({ revision: "same", entries: [{ key: "A", value: "original" }] });
      }),
  );
  await openEditor();
  expect(queryButton(m.dotenv_save())).toBeNull();
  expect(exchangeDotenvDraft).not.toHaveBeenCalled();
  await act(async () => finish());
  expect(queryButton(m.dotenv_compare())).toBeNull();
  await click(m.dotenv_save());
  expect(backend.SaveArtifactDotenv).toHaveBeenCalledExactlyOnceWith(
    "/example",
    "selected",
    "env",
    ".env",
    "same",
    [{ key: "A", value: "draft", originalKey: "A" }],
  );
});

it("pairs a rename made in both the draft and the file, keeping the file's row as the origin", () => {
  const pairs = compareEntries(
    [{ key: "API_HOST", value: "dev", originalKey: "HOST" }],
    [{ key: "API_HOST", value: "prod" }],
  );
  expect(pairs).toHaveLength(1);
  const result = resolveEntries(pairs, new Map([[0, "draft"]]));
  expect(Array.isArray(result) && finalEntries(result)).toEqual([
    { key: "API_HOST", value: "dev", originalKey: "API_HOST" },
  ]);
});
