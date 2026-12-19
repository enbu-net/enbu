import { act } from "react";
import { expect, it, vi } from "vite-plus/test";
import { createAppError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { m } from "../../paraglide/messages";
import {
  clickBackdrop,
  container,
  labelledInput,
  openDialog,
  pressEscape,
  queryButton,
  renderAndSettle,
  setupDom,
  settle,
  typeInto,
  withSession,
} from "../../test/dom";
import { defined } from "../../test/must";
import { HomePage } from "../../routes/index";
import { Artifacts } from "./artifacts";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));
setupDom();

const view = {
  files: [
    {
      id: "environment",
      path: ".env",
      mode: "dotenv",
      state: "unchanged",
      versions: 1,
      candidates: [],
    },
  ],
  recovery: [],
  outbox: 0,
  pending: 0,
};

async function click(label: string) {
  await act(async () => defined(queryButton(label)).click());
  await settle();
}

function setValue(id: number, value: string) {
  const field = Array.from(container.querySelectorAll("label")).find(
    (label) => label.textContent === m.dotenv_value({ number: id }),
  );
  const area = document.getElementById(defined(field).htmlFor);
  expect(area).toBeInstanceOf(HTMLTextAreaElement);
  act(() => {
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")?.set?.call(area, value);
    area?.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

it("masks values until asked, then edits, adds and removes in one local save", async () => {
  vi.mocked(backend.GetArtifacts).mockResolvedValue(view);
  vi.mocked(backend.ReadArtifactDotenv).mockResolvedValue({
    revision: "reviewed",
    entries: [
      { key: "COLOR", value: "blue" },
      { key: "REMOVE", value: "sample" },
    ],
  });
  const temporary = ".enbu-fixture.tmp";
  vi.mocked(backend.SaveArtifactDotenv).mockResolvedValueOnce({
    path: ".enbu-dotenv-test",
    temporary,
  });
  await renderAndSettle(<Artifacts path="/example" selection="selected" />);
  await click(m.dotenv_edit());
  expect(openDialog()).not.toBeNull();
  expect(defined(openDialog()).querySelector("textarea")).toBeNull();
  await click(m.dotenv_showValue({ number: 1 }));
  expect(defined(openDialog()).querySelector("textarea")?.value).toBe("blue");
  setValue(1, "red");
  await click(m.dotenv_remove({ number: 2 }));
  await click(m.dotenv_add());
  typeInto(labelledInput(m.dotenv_key({ number: 2 })), "EXTRA");
  setValue(2, "two\nlines");
  await click(m.dotenv_save());
  expect(backend.SaveArtifactDotenv).toHaveBeenCalledExactlyOnceWith(
    "/example",
    "selected",
    "environment",
    ".env",
    "reviewed",
    [
      { key: "COLOR", value: "red", originalKey: "COLOR" },
      { key: "EXTRA", value: "two\nlines" },
    ],
  );
  expect(backend.PushArtifacts).not.toHaveBeenCalled();
  expect(container.textContent).toContain(m.dotenv_copyWritten({ path: ".enbu-dotenv-test" }));
  expect(container.textContent).toContain(m.dotenv_cleanupRequired({ path: temporary }));
  await click(m.dotenv_done());
  expect(openDialog()).toBeNull();
});

it.each([
  ["Done", () => click(m.dotenv_done())],
  ["Escape", async () => act(() => pressEscape())],
  ["backdrop", async () => act(() => clickBackdrop())],
  ["already closed by the browser", async () => act(() => defined(openDialog()).close())],
] as const)(
  "keeps the saved result visible when %s cannot close the editor",
  async (trigger, dismiss) => {
    const mock = vi.mocked(backend);
    mock.GetArtifacts.mockResolvedValue(view);
    mock.ReadArtifactDotenv.mockResolvedValue({
      revision: "reviewed",
      entries: [{ key: "COLOR", value: "blue" }],
    });
    mock.SaveArtifactDotenv.mockResolvedValueOnce({ path: ".enbu-dotenv-test" });
    await renderAndSettle(<Artifacts path="/example" selection="selected" />);
    await click(m.dotenv_edit());
    await click(m.dotenv_showValue({ number: 1 }));
    setValue(1, "red");
    await click(m.dotenv_save());

    const dialog = defined(openDialog());
    const nativeClose = vi.spyOn(dialog, "close");
    mock.SetDotenvEditorOpen.mockRejectedValueOnce(createAppError("unavailable"));
    await dismiss();
    await settle();

    expect(nativeClose).toHaveBeenCalledTimes(trigger === "already closed by the browser" ? 1 : 0);
    expect(openDialog()).toBe(dialog);
    expect(dialog.textContent).toContain(m.error_unavailable());
    expect(dialog.textContent).toContain(m.dotenv_copyWritten({ path: ".enbu-dotenv-test" }));
    expect(defined(queryButton(m.dotenv_done())).disabled).toBe(false);
    await click(m.dotenv_done());
    expect(openDialog()).toBeNull();
    expect(mock.SetDotenvEditorOpen.mock.calls).toEqual([[true], [false], [false]]);
    expect(mock.SaveArtifactDotenv).toHaveBeenCalledOnce();
    expect(mock.PushArtifacts).not.toHaveBeenCalled();
  },
);

it("does not lose drafts when save fails, and requires confirmation on close", async () => {
  vi.mocked(backend.GetArtifacts).mockResolvedValue(view);
  vi.mocked(backend.ReadArtifactDotenv).mockResolvedValue({
    revision: "old",
    entries: [{ key: "COLOR", value: "blue" }],
  });
  vi.mocked(backend.SaveArtifactDotenv).mockRejectedValueOnce(createAppError("dotenv_changed"));
  await renderAndSettle(<Artifacts path="/example" selection="selected" />);
  await click(m.dotenv_edit());
  await click(m.dotenv_showValue({ number: 1 }));
  setValue(1, "not-yet-saved");
  await click(m.dotenv_save());
  expect(container.textContent).toContain(m.error_dotenv_changed());
  expect(defined(openDialog()).querySelector("textarea")?.value).toBe("not-yet-saved");
  await click(m.artifact_cancel());
  expect(openDialog()).not.toBeNull();
  await click(m.dotenv_discard());
  expect(openDialog()).toBeNull();
});

it("tracks a dotenv path explicitly and keeps ordinary binary tracking unchanged", async () => {
  vi.mocked(backend.GetArtifacts).mockResolvedValue({ ...view, files: [] });
  await renderAndSettle(<Artifacts path="/example" selection="selected" />);
  const field = container.querySelector<HTMLInputElement>(
    `input[aria-label="${m.artifact_path()}"]`,
  );
  typeInto(field, "project/.env.local");
  await click(m.artifact_add());
  expect(backend.TrackDotenvArtifact).toHaveBeenCalledExactlyOnceWith(
    "/example",
    "selected",
    "project/.env.local",
  );
  typeInto(field, "cert.der");
  await click(m.artifact_add());
  expect(backend.TrackArtifact).toHaveBeenCalledExactlyOnceWith("/example", "selected", "cert.der");
});

it("edits exact CRLF and LF values without changing existing line endings", async () => {
  vi.mocked(backend.GetArtifacts).mockResolvedValue(view);
  vi.mocked(backend.ReadArtifactDotenv).mockResolvedValue({
    revision: "exact",
    entries: [{ key: "ORIGINAL", value: "a\r\nb\nc\rd" }],
  });
  await renderAndSettle(<Artifacts path="/example" selection="selected" />);
  await click(m.dotenv_edit());
  await click(m.dotenv_showValue({ number: 1 }));
  expect(defined(openDialog()).querySelector("textarea")?.value).toBe('"a\\r\\nb\\nc\\rd"');
  typeInto(labelledInput(m.dotenv_key({ number: 1 })), "RENAMED");
  setValue(1, '"a\\r\\nb\\nc\\rd!');
  expect(defined(queryButton(m.dotenv_save())).disabled).toBe(true);
  setValue(1, '"a\\r\\nb\\nc\\rd!"');
  await click(m.dotenv_save());
  expect(backend.SaveArtifactDotenv).toHaveBeenCalledExactlyOnceWith(
    "/example",
    "selected",
    "environment",
    ".env",
    "exact",
    [{ key: "RENAMED", value: "a\r\nb\nc\rd!", originalKey: "ORIGINAL" }],
  );
});

it("releases the desktop close gate when the editor leaves the screen without Cancel", async () => {
  vi.mocked(backend.GetArtifacts).mockResolvedValue(view);
  vi.mocked(backend.ReadArtifactDotenv).mockResolvedValue({
    revision: "gate",
    entries: [{ key: "COLOR", value: "blue" }],
  });
  await renderAndSettle(<Artifacts path="/example" selection="selected" />);
  await click(m.dotenv_edit());
  expect(openDialog()).not.toBeNull();
  expect(vi.mocked(backend.SetDotenvEditorOpen).mock.lastCall).toEqual([true]);
  // A session change, such as signing out elsewhere, replaces the screen.
  await renderAndSettle(<p />);
  expect(vi.mocked(backend.SetDotenvEditorOpen).mock.lastCall).toEqual([false]);
});

it("keeps a Desktop draft across sign-in only for its owner and only after a fresh read", async () => {
  const repo = {
    path: "/example",
    has_remote: false,
    artifact: "selected",
    storage: "oci://ghcr.io/team/repo",
  };
  const show = (username?: string) =>
    renderAndSettle(
      withSession(<HomePage />, {
        repo,
        status: {
          authenticated: !!username,
          ...(username ? { username } : {}),
          workspace_configured: false,
        },
      }),
    );
  vi.mocked(backend.GetArtifacts).mockResolvedValue(view);
  vi.mocked(backend.ReadArtifactDotenv).mockResolvedValue({
    revision: "base",
    entries: [{ key: "COLOR", value: "blue" }],
  });
  await show("alice");
  await click(m.dotenv_edit());
  await click(m.dotenv_showValue({ number: 1 }));
  setValue(1, "alice draft");
  await show();
  expect(openDialog()).toBeNull();
  expect(backend.SetDotenvEditorOpen).toHaveBeenLastCalledWith(false);
  expect(JSON.stringify([localStorage, sessionStorage])).not.toContain("alice draft");
  await show("bob");
  await click(m.dotenv_edit());
  await click(m.dotenv_showValue({ number: 1 }));
  expect(defined(openDialog()).querySelector("textarea")?.value).toBe("blue");
  await show("alice");
  expect(openDialog()).toBeNull();
  vi.mocked(backend.ReadArtifactDotenv).mockRejectedValueOnce(createAppError("internal"));
  await click(m.dotenv_edit());
  expect(queryButton(m.dotenv_showValue({ number: 1 }))).toBeNull();
  expect(container.textContent).not.toContain(m.dotenv_recoveredDesktop());
  await click(m.common_retry());
  expect(container.textContent).toContain(m.dotenv_recoveredDesktop());
  expect(defined(openDialog()).querySelector("textarea")).toBeNull();
  await click(m.dotenv_showValue({ number: 1 }));
  expect(defined(openDialog()).querySelector("textarea")?.value).toBe("alice draft");
  await click(m.artifact_cancel());
  await click(m.dotenv_discard());
  await click(m.dotenv_edit());
  expect(container.textContent).not.toContain(m.dotenv_recoveredDesktop());
  await click(m.dotenv_showValue({ number: 1 }));
  expect(defined(openDialog()).querySelector("textarea")?.value).toBe("blue");
  setValue(1, "save this");
  await click(m.dotenv_save());
  await click(m.dotenv_done());
  await click(m.dotenv_edit());
  expect(container.textContent).not.toContain(m.dotenv_recoveredDesktop());
  expect(backend.PushArtifacts).not.toHaveBeenCalled();
});

it("keeps a local-storage editor mounted across an unrelated GitHub sign-in", async () => {
  const repo = {
    path: "/example",
    has_remote: false,
    artifact: "selected",
    storage: "s3://fixture",
  };
  const show = (username?: string) =>
    renderAndSettle(
      withSession(<HomePage />, {
        repo,
        status: {
          authenticated: !!username,
          ...(username ? { username } : {}),
          workspace_configured: true,
        },
      }),
    );
  vi.mocked(backend.GetArtifacts).mockResolvedValue(view);
  vi.mocked(backend.ReadArtifactDotenv).mockResolvedValue({
    revision: "base",
    entries: [{ key: "COLOR", value: "blue" }],
  });
  await show();
  await click(m.dotenv_edit());
  await click(m.dotenv_showValue({ number: 1 }));
  setValue(1, "local fixture edit");
  await show("fixture");
  expect(defined(openDialog()).querySelector("textarea")?.value).toBe("local fixture edit");
  expect(backend.ReadArtifactDotenv).toHaveBeenCalledOnce();
});
