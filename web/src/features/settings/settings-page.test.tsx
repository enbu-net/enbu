import { act } from "react";
import { beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { backend } from "../../lib/backend";
import { isRecord } from "../../lib/guards";
import { defaultSettings, getSettings, loadSettings, SettingsError } from "../../lib/settings";
import { localStorageKey } from "../../paraglide/runtime";
import {
  container,
  queryButton,
  root,
  settle,
  setupDom,
  typeInto,
  withSession,
} from "../../test/dom";
import { parseSettingsDocument, settingsDocument } from "./settings-document";
import { SettingsPage } from "./settings-page";
import { NumberSetting } from "./settings-controls";
import { SettingsJsonEditor } from "./settings-json-editor";

vi.mock("../../lib/backend", async () => ({
  backend: (await import("../../test/backend-mock")).createBackendMock(),
}));

setupDom();

beforeEach(() => {
  localStorage.setItem(localStorageKey, "en");
  loadSettings();
});

async function renderPage() {
  await act(async () => {
    root.render(<>{withSession(<SettingsPage onAddAccount={() => {}} />)}</>);
  });
  await settle();
}

function typeJson(text: string) {
  const area = container.querySelector<HTMLTextAreaElement>("textarea");
  act(() => {
    if (!area) return;
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, "value")?.set?.call(area, text);
    area.dispatchEvent(new Event("input", { bubbles: true }));
  });
}

describe("settings document", () => {
  it("round-trips the settings with the language", () => {
    const text = settingsDocument({ ...defaultSettings, fontSize: 16 }, "ja");
    expect(JSON.parse(text)).toEqual({
      theme: "system",
      sidebarWidth: 248,
      language: "ja",
      fontSize: 16,
      clipboardClearSeconds: 30,
    });
    expect(parseSettingsDocument(text, "en")).toEqual({
      ...defaultSettings,
      fontSize: 16,
      language: "ja",
    });
  });

  it("keeps the current language when the key is missing and refuses others", () => {
    expect(parseSettingsDocument("{}", "en").language).toBe("en");
    expect(() => parseSettingsDocument('{"language":"fr"}', "en")).toThrow("unknown language");
    expect(() => parseSettingsDocument("{", "en")).toThrow(SyntaxError);
    expect(() => parseSettingsDocument('{"fontsize":12}', "en")).toThrow(SettingsError);
  });
});

describe("SettingsPage", () => {
  it("keeps sidebar width settings beside the dedicated account-addition action", async () => {
    const addAccount = vi.fn();
    act(() => root.render(withSession(<SettingsPage onAddAccount={addAccount} />)));
    await settle();
    typeInto(container.querySelector<HTMLInputElement>("#sidebar-width"), "300");
    act(() => {
      queryButton("Add account")?.click();
    });
    expect(getSettings().sidebarWidth).toBe(300);
    expect(addAccount).toHaveBeenCalledTimes(1);
  });

  it("shows the sections and the app version", async () => {
    vi.mocked(backend).GetAppVersion.mockResolvedValueOnce("v1.2.3");
    await renderPage();
    for (const title of ["Accounts", "Display", "Security", "About"]) {
      expect(container.querySelector(`section[aria-label="${title}"]`)).not.toBeNull();
    }
    expect(container.textContent).toContain("v1.2.3");
  });

  it("saves a font size within range as it is typed", async () => {
    await renderPage();
    const input = container.querySelector<HTMLInputElement>("#font-size");
    typeInto(input, "18");
    expect(getSettings().fontSize).toBe(18);
    typeInto(input, "40");
    expect(getSettings().fontSize).toBe(18);
  });

  it("edits the same settings as JSON and goes back to the form", async () => {
    await renderPage();
    await act(async () => queryButton("Open as JSON")?.click());
    const area = container.querySelector<HTMLTextAreaElement>("textarea");
    const shown: unknown = JSON.parse(area?.value ?? "");
    expect(isRecord(shown) && shown.clipboardClearSeconds).toBe(30);

    typeJson('{ "theme": "dark", "clipboardClearSeconds": 0 }');
    await act(async () => queryButton("Open as form")?.click());
    expect(getSettings()).toEqual({ ...defaultSettings, theme: "dark", clipboardClearSeconds: 0 });
    expect(container.querySelector<HTMLInputElement>("#clipboard-clear")?.value).toBe("0");
  });

  it("stays in the JSON view with an error when the JSON is invalid", async () => {
    const log = vi.spyOn(console, "error").mockImplementation(() => {});
    await renderPage();
    await act(async () => queryButton("Open as JSON")?.click());
    typeJson('{ "fontSize": 99 }');
    await act(async () => queryButton("Save")?.click());
    expect(getSettings().fontSize).toBe(14);
    await act(async () => queryButton("Open as form")?.click());
    expect(container.querySelector("textarea")).not.toBeNull();
    log.mockRestore();
  });
  it("keeps storage settings and the dedicated account-addition action together", async () => {
    const addAccount = vi.fn();
    act(() =>
      root.render(
        withSession(<SettingsPage onAddAccount={addAccount} />, {
          repo: {
            path: "/workspace",
            artifact: "selection",
            has_remote: false,
            storage: "oci://ghcr.io/octo/workspace-enbu",
          },
        }),
      ),
    );
    await settle();
    expect(container.querySelector('section[aria-label="Workspace storage"]')).not.toBeNull();
    act(() => {
      queryButton("Add account")?.click();
    });
    expect(addAccount).toHaveBeenCalledTimes(1);
    expect(backend.StartOAuthLogin).not.toHaveBeenCalled();
  });
});

describe("pending native preference UI", () => {
  it("preserves requested numeric input and accepts an independent resize while focused", async () => {
    const commit = vi.fn();
    function show(value: number) {
      act(() =>
        root.render(
          <NumberSetting
            id="test-number"
            value={value}
            range={{ min: 0, max: 600 }}
            onCommit={commit}
          />,
        ),
      );
    }
    show(30);
    await settle();
    const input = container.querySelector<HTMLInputElement>("#test-number");
    typeInto(input, "6");
    typeInto(input, "60");
    show(60);
    expect(input?.value).toBe("60");
    show(340);
    expect(input?.value).toBe("340");
    typeInto(input, "341");
    expect(commit.mock.calls).toEqual([[6], [60], [341]]);
  });

  it("keeps number focus through the read-only native acknowledgment interval", async () => {
    const commit = vi.fn();
    function show(value: number, readOnly = false) {
      act(() =>
        root.render(
          <NumberSetting
            id="test-number"
            value={value}
            range={{ min: 10, max: 24 }}
            onCommit={commit}
            readOnly={readOnly}
          />,
        ),
      );
    }
    show(14);
    await settle();
    const input = container.querySelector<HTMLInputElement>("#test-number");
    act(() => {
      input?.focus();
    });
    expect(document.activeElement).toBe(input);
    typeInto(input, "15");
    show(15, true);
    expect(input?.readOnly).toBe(true);
    expect(input?.disabled).toBe(false);
    expect(document.activeElement).toBe(input);
    typeInto(input, "16");
    expect(commit.mock.calls).toEqual([[15]]);
    show(15);
    expect(input?.readOnly).toBe(false);
    expect(document.activeElement).toBe(input);
    typeInto(input, "16");
    expect(commit.mock.calls).toEqual([[15], [16]]);
  });

  it("does not expose an editable JSON draft while a save is pending", () => {
    const save = vi.fn();
    act(() =>
      root.render(<SettingsJsonEditor value="{}" onChange={() => {}} onSave={save} saving />),
    );
    const area = container.querySelector<HTMLTextAreaElement>("textarea");
    expect(area?.readOnly).toBe(true);
    act(() => {
      area?.dispatchEvent(new KeyboardEvent("keydown", { key: "s", ctrlKey: true, bubbles: true }));
    });
    expect(save).not.toHaveBeenCalled();
  });
});
