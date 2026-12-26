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

it("blocks preference editing and implicit copy until native initialization finishes", async () => {
  const state = createSettingsState(
    () => defaultSettings,
    () => {},
  );
  let finish!: (value: Settings) => void;
  const pending = new Promise<Settings>((resolve) => {
    finish = resolve;
  });
  const save = vi
    .fn<(previous: Settings | null, next: Settings) => Promise<void>>()
    .mockResolvedValue(undefined);
  const initializing = state.initialize({ load: () => pending, save });
  expect(state.getStatus().available).toBe(false);
  expect(state.clipboardAvailable()).toBe(false);
  expect(await state.update({ fontSize: 18 })).toBe(false);
  expect(save).not.toHaveBeenCalled();
  finish({ ...defaultSettings, fontSize: 19 });
  await initializing;
  expect(state.get().fontSize).toBe(19);
  expect(state.getStatus().available).toBe(true);
  expect(state.clipboardAvailable()).toBe(true);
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
    const save = vi
      .fn<(previous: Settings | null, value: Settings) => Promise<void>>()
      .mockResolvedValue(undefined);
    const first = createSettingsState(() => local, write);
    await first.initialize({ load: async () => null, save });
    expect(save).toHaveBeenCalledExactlyOnceWith(null, local);
    expect(first.get()).toEqual(local);

    save.mockClear();
    const restarted = createSettingsState(() => local, write);
    await restarted.initialize({ load: async () => native, save });
    expect(save).not.toHaveBeenCalled();
    expect(restarted.get()).toEqual(native);
  });

  it("does not cement defaults when the legacy storage is inaccessible", async () => {
    const log = vi.spyOn(console, "error").mockImplementation(() => {});
    const save = vi
      .fn<(previous: Settings | null, value: Settings) => Promise<void>>()
      .mockResolvedValue(undefined);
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
      .fn<(previous: Settings | null, value: Settings) => Promise<void>>()
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise);
    await state.initialize({ load: async () => defaultSettings, save });
    write.mockClear();

    const a = state.update({ fontSize: 15 });
    const b = state.update({ sidebarWidth: 300 });
    const c = state.update({ fontSize: 16 });
    expect(b).toBe(c);
    expect(state.get()).toEqual(defaultSettings);
    await Promise.resolve();
    expect(save).toHaveBeenCalledExactlyOnceWith(defaultSettings, {
      ...defaultSettings,
      fontSize: 15,
    });
    expect(state.getStatus().saving).toBe(true);
    first.resolve();
    expect(await a).toBe(true);
    await Promise.resolve();
    expect(state.get().fontSize).toBe(15);
    expect(state.getRequested().fontSize).toBe(16);
    expect(save).toHaveBeenLastCalledWith(
      { ...defaultSettings, fontSize: 15 },
      { ...defaultSettings, fontSize: 16, sidebarWidth: 300 },
    );
    second.resolve();
    expect(await b).toBe(true);
    expect(await c).toBe(true);
    expect(state.get()).toEqual({ ...defaultSettings, fontSize: 16, sidebarWidth: 300 });
    expect(state.getStatus()).toEqual({ saving: false, failed: false, available: true });
    expect(write).toHaveBeenCalledTimes(2);
  });

  it("blocks all native writes and copying when the authoritative load fails", async () => {
    const log = vi.spyOn(console, "error").mockImplementation(() => {});
    const write = vi.fn<(value: Settings) => void>();
    const state = createSettingsState(
      () => ({ ...defaultSettings, clipboardClearSeconds: 0 }),
      write,
    );
    const save = vi
      .fn<(previous: Settings | null, next: Settings) => Promise<void>>()
      .mockResolvedValue(undefined);
    await state.initialize({
      load: async () => {
        throw new Error("read error");
      },
      save,
    });
    expect(state.getStatus().failed).toBe(true);
    expect(await state.update({ fontSize: 16 })).toBe(false);
    expect(await state.update({ fontSize: 18 })).toBe(false);
    expect(state.get().fontSize).toBe(14);
    expect(save).not.toHaveBeenCalled();
    expect(write).not.toHaveBeenCalled();
    expect(state.clipboardAvailable()).toBe(false);
    // A fresh successfully loaded document restores operation.
    await state.initialize({ load: async () => defaultSettings, save });
    expect(state.clipboardAvailable()).toBe(true);
    expect(await state.update({ fontSize: 18 })).toBe(true);
    expect(state.get().fontSize).toBe(18);
    log.mockRestore();
  });

  it("drops failed fields rather than committing them with unrelated queued edits", async () => {
    const log = vi.spyOn(console, "error").mockImplementation(() => {});
    const state = createSettingsState(
      () => defaultSettings,
      () => {},
    );
    let reject!: (reason: Error) => void;
    const failed = new Promise<void>((_resolve, fail) => {
      reject = fail;
    });
    const save = vi
      .fn<(previous: Settings | null, next: Settings) => Promise<void>>()
      .mockReturnValueOnce(failed)
      .mockResolvedValueOnce(undefined);
    await state.initialize({ load: async () => defaultSettings, save });
    const a = state.update({ clipboardClearSeconds: 0 });
    const b = state.update({ sidebarWidth: 300 });
    expect(state.getRequested()).toEqual({
      ...defaultSettings,
      clipboardClearSeconds: 0,
      sidebarWidth: 300,
    });
    reject(new Error("no space"));
    expect(await a).toBe(false);
    expect(await b).toBe(true);
    expect(state.get()).toEqual({ ...defaultSettings, sidebarWidth: 300 });
    expect(state.getRequested()).toEqual(state.get());
    expect(state.getStatus().failed).toBe(true);
    log.mockRestore();
  });

  it("drains all queued edits before accepting native close", async () => {
    const state = createSettingsState(
      () => defaultSettings,
      () => {},
    );
    const first = deferredWrite();
    const second = deferredWrite();
    const save = vi
      .fn<(previous: Settings | null, next: Settings) => Promise<void>>()
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise);
    await state.initialize({ load: async () => defaultSettings, save });
    const a = state.update({ sidebarWidth: 258 });
    const b = state.update({ sidebarWidth: state.getRequested().sidebarWidth + 10 });
    const closed = vi.fn();
    const closing = state.prepareClose().then(closed);
    expect(await state.update({ fontSize: 19 })).toBe(false);
    expect(closed).not.toHaveBeenCalled();
    first.resolve();
    expect(await a).toBe(true);
    await Promise.resolve();
    expect(closed).not.toHaveBeenCalled();
    expect(save).toHaveBeenLastCalledWith(
      { ...defaultSettings, sidebarWidth: 258 },
      { ...defaultSettings, sidebarWidth: 268 },
    );
    second.resolve();
    expect(await b).toBe(true);
    await closing;
    expect(closed).toHaveBeenCalledExactlyOnceWith(true);
    expect(state.get().sidebarWidth).toBe(268);
  });
  it("keeps the native busy gate until queued writes and their acknowledgments are complete", async () => {
    const state = createSettingsState(
      () => defaultSettings,
      () => {},
    );
    const first = deferredWrite();
    const second = deferredWrite();
    const busy = vi.fn<(value: boolean) => Promise<void>>().mockResolvedValue(undefined);
    const save = vi
      .fn<(previous: Settings | null, next: Settings) => Promise<void>>()
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise);
    await state.initialize({ load: async () => defaultSettings, save, setBusy: busy });
    const a = state.update({ sidebarWidth: 258 });
    await Promise.resolve();
    await Promise.resolve();
    const b = state.update({ sidebarWidth: 268 });
    const closing = state.prepareClose();
    expect(busy.mock.calls).toEqual([[true]]);
    first.resolve();
    expect(await a).toBe(true);
    expect(busy.mock.calls).toEqual([[true]]);
    second.resolve();
    expect(await b).toBe(true);
    expect(await closing).toBe(true);
    expect(busy.mock.calls).toEqual([[true], [false]]);
  });
  it("does not accept phantom edits while the native idle release reply is held", async () => {
    const state = createSettingsState(
      () => defaultSettings,
      () => {},
    );
    const release = deferredWrite();
    const gateCleared = deferredWrite();
    const save = vi
      .fn<(previous: Settings | null, next: Settings) => Promise<void>>()
      .mockResolvedValue(undefined);
    // The native flag is already false, but the bridge reply is delayed.
    let nativeBusy = false;
    const busy = vi.fn(async (value: boolean) => {
      nativeBusy = value;
      if (!value) {
        gateCleared.resolve();
        await release.promise;
      }
    });
    await state.initialize({ load: async () => defaultSettings, save, setBusy: busy });
    expect(await state.update({ sidebarWidth: 300 })).toBe(true);
    await gateCleared.promise;
    expect(nativeBusy).toBe(false);
    expect(state.getStatus()).toEqual({ saving: true, failed: false, available: false });
    expect(await state.update({ sidebarWidth: 310 })).toBe(false);
    expect(state.getRequested().sidebarWidth).toBe(300);
    expect(state.get().sidebarWidth).toBe(300);
    expect(save).toHaveBeenCalledOnce();

    // Window close waits for the release acknowledgment; an idle app-level
    // quit cannot lose a newly accepted edit because there is none.
    const closed = vi.fn();
    const closing = state.prepareClose().then(closed);
    expect(closed).not.toHaveBeenCalled();
    release.resolve();
    await closing;
    expect(closed).toHaveBeenCalledExactlyOnceWith(true);
    expect(state.get()).toEqual({ ...defaultSettings, sidebarWidth: 300 });
    state.cancelClose();
    expect(state.getStatus().available).toBe(true);
    expect(await state.update({ sidebarWidth: 320 })).toBe(true);
    await state.prepareClose();
    expect(state.get().sidebarWidth).toBe(320);
  });

  it("drains edits enqueued by a prior acknowledgment before releasing the native gate", async () => {
    const state = createSettingsState(
      () => defaultSettings,
      () => {},
    );
    const first = deferredWrite();
    const busy = vi.fn<(value: boolean) => Promise<void>>().mockResolvedValue(undefined);
    const save = vi
      .fn<(previous: Settings | null, next: Settings) => Promise<void>>()
      .mockReturnValueOnce(first.promise)
      .mockResolvedValueOnce(undefined);
    await state.initialize({ load: async () => defaultSettings, save, setBusy: busy });
    const editing = state.update({ sidebarWidth: 300 }).then((saved) => {
      expect(saved).toBe(true);
      return state.update({ sidebarWidth: 310 });
    });
    first.resolve();
    expect(await editing).toBe(true);
    expect(await state.prepareClose()).toBe(true);
    expect(busy.mock.calls).toEqual([[true], [false]]);
    expect(state.get().sidebarWidth).toBe(310);
  });
});
