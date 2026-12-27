import type { ComponentProps } from "react";
import { Flex, styled } from "styled-system/jsx";
import { NativeSelect } from "./ui/native-select";
import { isOneOf } from "../lib/guards";
import { getLocale, locales, setLocale, type Locale } from "../paraglide/runtime";
import { m } from "../paraglide/messages";
import { useSettingsStatus } from "../lib/use-settings";

type LanguageSelectorProps = ComponentProps<typeof Flex> & {
  /** false when the caller labels the select itself (its id is language-select). */
  label?: boolean;
};

const localeNames: Record<Locale, string> = { en: "English", ja: "日本語" };

export function LanguageSelector({ label = true, ...props }: LanguageSelectorProps) {
  const { saving } = useSettingsStatus();
  return (
    <Flex alignItems="center" gap="2" {...props}>
      {label && (
        <styled.label htmlFor="language-select" fontSize="sm" color="fg.muted">
        {m.app_language()}
      </styled.label>
      )}
      <NativeSelect
        id="language-select"
        value={getLocale()}
        disabled={saving}
        // Switching reloads the page, which renders every message in the new locale.
        onChange={(event) => {
          const next = event.target.value;
          if (isOneOf(locales, next)) void setLocale(next);
        }}
        style={{ width: "148px" }}
      >
        {locales.map((locale) => (
          <option key={locale} value={locale}>
            {localeNames[locale]}
          </option>
        ))}
      </NativeSelect>
    </Flex>
  );
}
