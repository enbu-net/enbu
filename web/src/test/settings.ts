import { isRecord } from "../lib/guards";
import { settingsStorageKey } from "../lib/settings";

/** The settings object as saved in localStorage, unchecked. */
export function storedSettings(): Record<string, unknown> {
  const saved: unknown = JSON.parse(localStorage.getItem(settingsStorageKey) ?? "{}");
  return isRecord(saved) ? saved : {};
}
