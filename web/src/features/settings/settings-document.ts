import { isOneOf, isRecord } from "../../lib/guards";
import { parseSettings, type Settings } from "../../lib/settings";
import { locales, type Locale } from "../../paraglide/runtime";

/** What the JSON view shows: the settings and the language, in one object. */
export type SettingsDocument = Settings & { language: Locale };

export function settingsDocument(settings: Settings, language: Locale): string {
  const document: SettingsDocument = {
    theme: settings.theme,
    sidebarWidth: settings.sidebarWidth,
    language,
    fontSize: settings.fontSize,
    clipboardClearSeconds: settings.clipboardClearSeconds,
  };
  return `${JSON.stringify(document, null, 2)}\n`;
}

/**
 * Reads the JSON view. Throws on text that is not JSON, an unknown key or a
 * bad value; a missing key takes its default and a missing language keeps the
 * current one.
 */
export function parseSettingsDocument(text: string, language: Locale): SettingsDocument {
  const value: unknown = JSON.parse(text);
  const settings = parseSettings(value, ["language"]);
  const next = isRecord(value) && "language" in value ? value.language : language;
  if (!isOneOf(locales, next)) throw new Error("unknown language");
  return { ...settings, language: next };
}
