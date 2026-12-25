import { createStore } from "./store";
import { isOneOf, isRecord } from "./guards";

/**
 * The person's display and clipboard settings, one JSON object like VS Code's
 * settings.json. The settings screen edits it as a form or as JSON; both
 * write the same object. Desktop uses durable native storage; VS Code and
 * the browser preview keep their own localStorage. The language is not here:
 * Paraglide keeps it, and the settings screen shows it beside these.
 */

export const themePreferences = ["system", "light", "dark"] as const;
export type ThemePreference = (typeof themePreferences)[number];

export type Settings = {
  theme: ThemePreference;
  sidebarWidth: number;
  /** The body text size in px; every other text size scales with it. */
  fontSize: number;
  /** Seconds after which a copied secret value is cleared from the clipboard; 0 keeps it. */
  clipboardClearSeconds: number;
};

export const defaultSettings: Settings = {
  theme: "system",
  sidebarWidth: 248,
  fontSize: 14,
  clipboardClearSeconds: 30,
};

export const sidebarWidthRange = { min: 200, max: 420 } as const;
export const fontSizeRange = { min: 10, max: 24 } as const;
export const clipboardClearRange = { min: 0, max: 600 } as const;

export const settingsStorageKey = "enbu-settings";

/** Why a settings value was refused: the key, and what it must be. */
export class SettingsError extends Error {
  constructor(
    readonly key: string,
    readonly expected: string,
  ) {
    super(`${key}: ${expected}`);
    this.name = "SettingsError";
  }
}

function integerIn(range: { min: number; max: number }) {
  return (value: unknown): number | undefined =>
    typeof value === "number" && Number.isInteger(value) && value >= range.min && value <= range.max
      ? value
      : undefined;
}

function rangeText(range: { min: number; max: number }) {
  return `${range.min}-${range.max}`;
}

/** For each setting: its value when valid, else undefined, and what it must be. */
const fields: {
  [K in keyof Settings]: { read: (value: unknown) => Settings[K] | undefined; expected: string };
} = {
  theme: {
    read: (value) => (isOneOf(themePreferences, value) ? value : undefined),
    expected: themePreferences.map((name) => `"${name}"`).join(" | "),
  },
  sidebarWidth: { read: integerIn(sidebarWidthRange), expected: rangeText(sidebarWidthRange) },
  fontSize: { read: integerIn(fontSizeRange), expected: rangeText(fontSizeRange) },
  clipboardClearSeconds: {
    read: integerIn(clipboardClearRange),
    expected: rangeText(clipboardClearRange),
  },
};

/**
 * Builds settings from a record: each present key goes through read, and
 * onInvalid decides what a bad value does (throw, or keep the default).
 */
function fromRecord(record: Record<string, unknown>, onInvalid: (key: keyof Settings) => void) {
  function pick<K extends keyof Settings>(key: K): Settings[K] {
    if (!(key in record)) return defaultSettings[key];
    const value = fields[key].read(record[key]);
    if (value !== undefined) return value;
    onInvalid(key);
    return defaultSettings[key];
  }
  return {
    theme: pick("theme"),
    sidebarWidth: pick("sidebarWidth"),
    fontSize: pick("fontSize"),
    clipboardClearSeconds: pick("clipboardClearSeconds"),
  } satisfies Settings;
}

/**
 * Checks settings a person wrote. Missing keys take their defaults; an
 * unknown key or a bad value throws SettingsError, so a typo is reported
 * instead of being ignored.
 */
export function parseSettings(value: unknown, allowed: readonly string[] = []): Settings {
  if (!isRecord(value)) throw new SettingsError("", "a JSON object");
  for (const key of Object.keys(value)) {
    if (!(key in fields) && !allowed.includes(key)) throw new SettingsError(key, "unknown setting");
  }
  return fromRecord(value, (key) => {
    throw new SettingsError(key, fields[key].expected);
  });
}

function decodeLocalSettings(raw: string | null): Settings {
  let saved: unknown;
  try {
    saved = JSON.parse(raw ?? "{}");
  } catch {
    return { ...defaultSettings };
  }
  if (!isRecord(saved)) return { ...defaultSettings };
  return fromRecord(saved, () => {});
}

/** The saved settings; a value that is missing or invalid takes its default. */
export function readSettings(): Settings {
  try {
    return decodeLocalSettings(localStorage.getItem(settingsStorageKey));
  } catch {
    return { ...defaultSettings };
  }
}

function saveSettings(settings: Settings) {
  try {
    localStorage.setItem(settingsStorageKey, JSON.stringify(settings));
  } catch {
    // Without storage the settings last until the page reloads.
  }
}

/** The desktop writes a complete preference document through its native host. */
export type SettingsPersistence = {
  load: () => Promise<unknown>;
  save: (settings: Settings) => Promise<void>;
};

// The form can send many edits in a row (e.g. resizing the sidebar). Only one
// native write is outstanding; queued changes coalesce into the latest
// document. A setting becomes committed in the app only after the write
// succeeds, and a failed write must not replace the previously saved value.
export function createSettingsState(
  read: () => Settings,
  write: (settings: Settings) => void,
  migrate: () => Settings = read,
) {
  const store = createStore<Settings>(read());
  const status = createStore({ saving: false, failed: false });
  type Pending = {
    settings: Settings;
    result: Promise<boolean>;
    complete: (saved: boolean) => void;
  };
  let persistence: SettingsPersistence | undefined;
  let queued: Pending | undefined;
  let writing: Pending | undefined;
  let draining = false;

  function apply(next: Settings) {
    write(next);
    store.set(next);
  }

  async function initialize(native: SettingsPersistence): Promise<void> {
    persistence = native;
    status.set({ saving: true });
    try {
      const saved = await native.load();
      // Only a missing native file may import the old WebView preference
      // object. Never replace an existing file with stale localStorage.
      // Unlike the normal fallback read, migration must fail if the old
      // storage cannot be accessed. Do not cement defaults over a user's
      // temporarily inaccessible preferences.
      const next = saved === null ? migrate() : parseSettings(saved);
      if (saved === null) await native.save(next);
      apply(next);
      status.set({ failed: false });
    } catch (err) {
      console.error("loading desktop preferences failed", err);
      status.set({ failed: true });
    } finally {
      status.set({ saving: false });
    }
  }

  async function drain(native: SettingsPersistence) {
    while (queued) {
      const job = queued;
      queued = undefined;
      writing = job;
      let saved = false;
      try {
        // oxlint-disable-next-line eslint/no-await-in-loop -- native writes must commit in order.
        await native.save(job.settings);
        apply(job.settings);
        status.set({ failed: false });
        saved = true;
      } catch (err) {
        console.error("saving desktop preferences failed", err);
        status.set({ failed: true });
      } finally {
        writing = undefined;
        job.complete(saved);
      }
    }
    draining = false;
    status.set({ saving: false });
  }

  function update(change: Partial<Settings>): Promise<boolean> {
    const next = parseSettings({
      ...(queued?.settings ?? writing?.settings ?? store.get()),
      ...change,
    });
    const native = persistence;
    if (!native) {
      // Keep localStorage behavior synchronous for the browser and editor.
      apply(next);
      return Promise.resolve(true);
    }
    if (queued) {
      queued.settings = next;
      return queued.result;
    }
    let complete!: (saved: boolean) => void;
    const result = new Promise<boolean>((resolve) => {
      complete = resolve;
    });
    queued = { settings: next, result, complete };
    if (!draining) {
      draining = true;
      status.set({ saving: true });
      void drain(native);
    }
    return result;
  }

  return {
    get: store.get,
    subscribe: store.subscribe,
    load: () => {
      store.set(read());
      return store.get();
    },
    initialize,
    update,
    getStatus: status.get,
    subscribeStatus: status.subscribe,
  };
}

const settings = createSettingsState(readSettings, saveSettings, () =>
  decodeLocalSettings(localStorage.getItem(settingsStorageKey)),
);

export const getSettings = settings.get;
export const subscribeSettings = settings.subscribe;
/** Reads the local settings again when running without native storage. */
export const loadSettings = settings.load;
export const initializeSettingsPersistence = settings.initialize;
/** Validates immediately, then applies only after persistence succeeds. */
export const updateSettings = settings.update;
export const getSettingsStatus = settings.getStatus;
export const subscribeSettingsStatus = settings.subscribeStatus;

const textScaleVariable = "--enbu-text-scale";

/** Scales every text size token (see panda.config.ts) so the body text is fontSize px. */
export function applyFontSize(fontSize: number, root: HTMLElement = document.documentElement) {
  root.style.setProperty(textScaleVariable, String(fontSize / defaultSettings.fontSize));
}

/** Shows the saved text size and keeps it in step with the settings. */
export function startTextSize(): () => void {
  applyFontSize(getSettings().fontSize);
  return subscribeSettings(() => applyFontSize(getSettings().fontSize));
}
