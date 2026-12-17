import { act } from "react";
import { expect, it, vi } from "vite-plus/test";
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
  withSession,
} from "../../test/dom";
import { defined } from "../../test/must";
import { Artifacts } from "./artifacts";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
vi.mock("../../lib/host", () => ({ host: "vscode" }));
vi.mock("../../lib/platform", () => ({ exchangeDotenvDraft: vi.fn() }));
setupDom();

async function click(name: string) {
  await act(async () => defined(queryButton(name)).click());
  await settle();
}

async function showEditor(refresh = vi.fn(async () => {})) {
  vi.mocked(backend.GetArtifacts).mockResolvedValue({
    files: [
      { id: "env", path: ".env", mode: "dotenv", state: "unchanged", versions: 1, candidates: [] },
    ],
    recovery: [],
    outbox: 0,
    pending: 0,
  });
  vi.mocked(backend.ReadArtifactDotenv).mockResolvedValue({
    revision: "fixture",
    entries: [{ key: "FILE", value: "disk" }],
  });
  await renderAndSettle(
    withSession(<Artifacts path="/example" selection="selected" />, {
      status: { authenticated: true, workspace_configured: false, username: "fixture" },
      refresh,
    }),
  );
  await click(m.dotenv_edit());
}

it("does not load file-derived edits while draft access is unknown; retry restores the draft", async () => {
  const retained = JSON.stringify({
    revision: "fixture",
    entries: [{ id: 0, key: "RETAINED", value: "fixture", exact: false }],
  });
  vi.mocked(exchangeDotenvDraft).mockResolvedValueOnce(false).mockResolvedValueOnce(retained);
  await showEditor();
  expect(backend.ReadArtifactDotenv).toHaveBeenCalledOnce();
  expect(container.textContent).toContain(m.dotenv_draftAccessUnavailable());
  expect(queryButton(m.dotenv_save())).toBeNull();
  expect(labelledInput(m.dotenv_key({ number: 1 }))).toBeNull();
  await click(m.common_retry());
  expect(defined(labelledInput(m.dotenv_key({ number: 1 }))).value).toBe("RETAINED");
  expect(backend.SaveArtifactDotenv).not.toHaveBeenCalled();
});

it("can retain an active edit again and clear it without reloading the file", async () => {
  const refresh = vi.fn(async () => {});
  vi.mocked(exchangeDotenvDraft)
    .mockResolvedValueOnce("")
    .mockResolvedValueOnce(false)
    .mockResolvedValue(true);
  await showEditor(refresh);
  typeInto(labelledInput(m.dotenv_key({ number: 1 })), "ACTIVE");
  await settle();
  expect(container.textContent).toContain(m.dotenv_draftUnavailable());
  await click(m.dotenv_retryRetain());
  expect(refresh).toHaveBeenCalledWith({ force: true });
  expect(backend.ReadArtifactDotenv).toHaveBeenCalledOnce();
  expect(defined(labelledInput(m.dotenv_key({ number: 1 }))).value).toBe("ACTIVE");
  expect(container.textContent).toContain(m.dotenv_draftRetained());
  await click(m.artifact_cancel());
  await click(m.dotenv_discard());
  expect(vi.mocked(exchangeDotenvDraft).mock.lastCall?.[2]).toBe("");
  expect(backend.SaveArtifactDotenv).not.toHaveBeenCalled();
});
