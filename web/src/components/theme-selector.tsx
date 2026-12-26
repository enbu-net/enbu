import type { ComponentProps } from "react";
import { Flex, styled } from "styled-system/jsx";
import { NativeSelect } from "./ui/native-select";
import { isOneOf } from "../lib/guards";
import { themePreferences, type ThemePreference } from "../lib/settings";
import { useHost, type Host } from "../lib/use-host";
import { useThemePreference, useSettingsStatus } from "../lib/use-settings";
import { m } from "../paraglide/messages";

type ThemeSelectorProps = ComponentProps<typeof Flex> & {
  /** false when the caller labels the select itself (its id is theme-select). */
  label?: boolean;
};

function preferenceName(preference: ThemePreference, host: Host): string {
  switch (preference) {
    case "system":
      // In VS Code, "system" follows the editor's color theme.
      return host === "vscode" ? m.theme_matchEditor() : m.theme_system();
    case "light":
      return m.theme_light();
    case "dark":
      return m.theme_dark();
  }
}

export function ThemeSelector({ label = true, ...props }: ThemeSelectorProps) {
  const [preference, setPreference] = useThemePreference();
  const { available } = useSettingsStatus();
  const host = useHost();
  return (
    <Flex alignItems="center" gap="2" {...props}>
      {label && (
        <styled.label htmlFor="theme-select" fontSize="sm" color="fg.muted">
        {m.theme_label()}
      </styled.label>
      )}
      <NativeSelect
        id="theme-select"
        value={preference}
        disabled={!available}
        onChange={(event) => {
          const next = event.target.value;
          if (isOneOf(themePreferences, next)) setPreference(next);
        }}
        style={{ width: "148px" }}
      >
        {themePreferences.map((option) => (
          <option key={option} value={option}>
            {preferenceName(option, host)}
          </option>
        ))}
      </NativeSelect>
    </Flex>
  );
}
