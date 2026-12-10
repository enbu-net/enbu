import { useSyncExternalStore } from "react";
import { getSettings, subscribeSettings, type Settings, type ThemePreference } from "./settings";
import { setThemePreference } from "./theme";

/** The current settings; re-renders when they change. */
export function useSettings(): Settings {
  return useSyncExternalStore(subscribeSettings, getSettings);
}

export function useThemePreference(): [ThemePreference, (next: ThemePreference) => void] {
  return [useSettings().theme, setThemePreference];
}
