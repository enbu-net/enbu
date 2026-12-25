import { beforeEach, describe, expect, it, vi } from "vite-plus/test";
import {
  applyFontSize,
  defaultSettings,
  createSettingsState,
  getSettings,
  loadSettings,
  parseSettings,
  readSettings,
  settingsStorageKey,
  SettingsError,
  startTextSize,
  updateSettings,
  type Settings,
} from "./settings";

beforeEach(() => {
  localStorage.clear();
  loadSettings();
  document.documentElement.style.removeProperty("--enbu-text-scale");
});

describe("parseSettings", () => {
  it("fills missing keys with defaults", () => {
    expect(parseSettings({ fontSize: 16 })).toEqual({ ...defaultSettings, fontSize: 16 });
  });

  it("refuses unknown keys, bad values and non-objects", () => {
    expect(() => parseSettings({ fontsize: 16 })).toThrow(SettingsError);
    expect(() => parseSettings({ theme: "sepia" })).toThrow(SettingsError);
    expect(() => parseSettings({ fontSize: 9 })).toThrow(SettingsError);
    expect(() => parseSettings({ fontSize: 14.5 })).toThrow(SettingsError);
    expect(() => parseSettings({ clipboardClearSeconds: -1 })).toThrow(SettingsError);
    expect(() => parseSettings([])).toThrow(SettingsError);
    expect(() => parseSettings(null)).toThrow(SettingsError);
  });

  it("accepts the extra keys the caller allows", () => {
    expect(parseSettings({ language: "ja" }, ["language"])).toEqual(defaultSettings);
  });
});

describe("sidebar width", () => {
  it("persists a valid width and rejects out-of-range values", () => {
    void updateSettings({ sidebarWidth: 320 });
    expect(readSettings().sidebarWidth).toBe(320);
    expect(() => updateSettings({ sidebarWidth: 100 })).toThrow(SettingsError);
    expect(() => updateSettings({ sidebarWidth: 500 })).toThrow(SettingsError);
  });
});

describe("readSettings", () => {
  it("keeps the valid saved values and drops the rest", () => {
    localStorage.setItem(
      settingsStorageKey,
      JSON.stringify({ theme: "dark", fontSize: 99, clipboardClearSeconds: 0 }),
    );
    expect(readSettings()).toEqual({
      ...defaultSettings,
      theme: "dark",
      fontSize: 14,
      clipboardClearSeconds: 0,
    });
  });

  it("falls back to the defaults on broken JSON or refused storage", () => {
    localStorage.setItem(settingsStorageKey, "{");
    expect(readSettings()).toEqual(defaultSettings);
    const getItem = vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("denied");
    });
    expect(readSettings()).toEqual(defaultSettings);
    getItem.mockRestore();
  });
});

describe("updateSettings", () => {
  it("saves the whole object and refuses an invalid change", () => {
    void updateSettings({ fontSize: 18 });
    expect(getSettings().fontSize).toBe(18);
    expect(JSON.parse(localStorage.getItem(settingsStorageKey) ?? "")).toEqual({
      ...defaultSettings,
      fontSize: 18,
    });
    expect(() => updateSettings({ fontSize: 30 })).toThrow(SettingsError);
    expect(getSettings().fontSize).toBe(18);
  });
});

describe("text size", () => {
  it("scales the text tokens from the default size and follows changes", () => {
    applyFontSize(21);
    expect(document.documentElement.style.getPropertyValue("--enbu-text-scale")).toBe("1.5");

    const stop = startTextSize();
    expect(document.documentElement.style.getPropertyValue("--enbu-text-scale")).toBe("1");
    void updateSettings({ fontSize: 24 });
    expect(document.documentElement.style.getPropertyValue("--enbu-text-scale")).toBe(
      String(24 / 14),
    );
    stop();
  });
});

function deferredWrite() {
  let resolve!: () => void;
  const promise = new Promise<void>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

describe("desktop settings persistence", () => {
  it("imports old WebView settings only if native preferences are absent", async () => {
    const local = { ...defaultSettings, fontSize: 17 };
    const native = { ...defaultSettings, fontSize: 20, theme: "dark" } satisfies Settings;
    const write = vi.fn<(value: Settings) => void>();
    const save = vi.fn<(value: Settings) => Promise<void>>().mockResolvedValue(undefined);
    const first = createSettingsState(() => local, write);
    await first.initialize({ load: async () => null, save });
    expect(save).toHaveBeenCalledExactlyOnceWith(local);
    expect(first.get()).toEqual(local);

    save.mockClear();
    const restarted = createSettingsState(() => local, write);
    await restarted.initialize({ load: async () => native, save });
    expect(save).not.toHaveBeenCalled();
    expect(restarted.get()).toEqual(native);
  });

  it("does not cement defaults when the legacy storage is inaccessible", async () => {
    const log = vi.spyOn(console, "error").mockImplementation(() => {});
    const save = vi.fn<(value: Settings) => Promise<void>>().mockResolvedValue(undefined);
    const state = createSettingsState(
      () => defaultSettings,
      () => {},
      () => {
        throw new Error("legacy storage denied");
      },
    );
    await state.initialize({ load: async () => null, save });
    expect(save).not.toHaveBeenCalled();
    expect(state.getStatus().failed).toBe(true);
    log.mockRestore();
  });

  it("acknowledges only persisted values and coalesces queued changes in order", async () => {
    const write = vi.fn<(value: Settings) => void>();
    const state = createSettingsState(() => defaultSettings, write);
    const first = deferredWrite();
    const second = deferredWrite();
    const save = vi
      .fn<(value: Settings) => Promise<void>>()
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise);
    await state.initialize({ load: async () => defaultSettings, save });
    write.mockClear();

    const a = state.update({ fontSize: 15 });
    const b = state.update({ sidebarWidth: 300 });
    const c = state.update({ fontSize: 16 });
    expect(b).toBe(c);
    expect(state.get()).toEqual(defaultSettings);
    expect(save).toHaveBeenCalledExactlyOnceWith({ ...defaultSettings, fontSize: 15 });
    expect(state.getStatus().saving).toBe(true);
    first.resolve();
    expect(await a).toBe(true);
    expect(state.get().fontSize).toBe(15);
    expect(save).toHaveBeenLastCalledWith({ ...defaultSettings, fontSize: 16, sidebarWidth: 300 });
    second.resolve();
    expect(await b).toBe(true);
    expect(await c).toBe(true);
    expect(state.get()).toEqual({ ...defaultSettings, fontSize: 16, sidebarWidth: 300 });
    expect(state.getStatus()).toEqual({ saving: false, failed: false });
    expect(write).toHaveBeenCalledTimes(2);
  });

  it("leaves an existing file untouched when load fails and keeps the last saved value on write failure", async () => {
    const log = vi.spyOn(console, "error").mockImplementation(() => {});
    const write = vi.fn<(value: Settings) => void>();
    const state = createSettingsState(() => defaultSettings, write);
    const save = vi
      .fn<(value: Settings) => Promise<void>>()
      .mockRejectedValueOnce(new Error("no space"))
      .mockResolvedValueOnce(undefined);
    await state.initialize({
      load: async () => {
        throw new Error("read error");
      },
      save,
    });
    expect(save).not.toHaveBeenCalled();
    expect(state.getStatus().failed).toBe(true);
    expect(await state.update({ fontSize: 16 })).toBe(false);
    expect(state.get().fontSize).toBe(14);
    expect(write).not.toHaveBeenCalled();
    expect(await state.update({ fontSize: 18 })).toBe(true);
    expect(state.get().fontSize).toBe(18);
    expect(state.getStatus().failed).toBe(false);
    log.mockRestore();
  });
});
