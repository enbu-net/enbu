import { useSyncExternalStore } from "react";
import { isOneOf, isRecord } from "./guards";

/**
 * The person's display and clipboard settings, one JSON object like VS Code's
 * settings.json. The settings screen edits it as a form or as JSON; both
 * write the same object. It lives in localStorage, so each host (the desktop
 * app, VS Code, the browser preview) keeps its own. The language is not here:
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

/** The saved settings; a value that is missing or invalid takes its default. */
export function readSettings(): Settings {
  let saved: unknown;
  try {
    saved = JSON.parse(localStorage.getItem(settingsStorageKey) ?? "{}");
  } catch {
    return { ...defaultSettings };
  }
  if (!isRecord(saved)) return { ...defaultSettings };
  return fromRecord(saved, () => {});
}

function saveSettings(settings: Settings) {
  try {
    localStorage.setItem(settingsStorageKey, JSON.stringify(settings));
  } catch {
    // Without storage the settings last until the page reloads.
  }
}

let current: Settings = readSettings();
const listeners = new Set<() => void>();

export function getSettings(): Settings {
  return current;
}

/** Reads the saved settings again, as on startup. */
export function loadSettings(): Settings {
  current = readSettings();
  for (const listener of listeners) listener();
  return current;
}

/** Saves and applies settings at once. Throws SettingsError for an invalid value. */
export function updateSettings(change: Partial<Settings>) {
  const next = parseSettings({ ...current, ...change });
  current = next;
  saveSettings(next);
  for (const listener of listeners) listener();
}

export function subscribeSettings(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function useSettings(): Settings {
  return useSyncExternalStore(subscribeSettings, getSettings);
}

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
