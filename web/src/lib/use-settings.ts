import { useSyncExternalStore } from "react";
import {
  getSettings,
  subscribeSettings,
  getSettingsStatus,
  subscribeSettingsStatus,
  type Settings,
  type ThemePreference,
} from "./settings";
import { setThemePreference } from "./theme";

/** The current settings; re-renders when they change. */
export function useSettings(): Settings {
  return useSyncExternalStore(subscribeSettings, getSettings);
}

export function useSettingsStatus() {
  return useSyncExternalStore(subscribeSettingsStatus, getSettingsStatus);
}

export function useThemePreference(): [ThemePreference, (next: ThemePreference) => void] {
  return [useSettings().theme, setThemePreference];
}
