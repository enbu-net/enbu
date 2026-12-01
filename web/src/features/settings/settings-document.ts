import {
  clipboardClearRange,
  sidebarWidthRange,
  fontSizeRange,
  parseSettings,
  themePreferences,
  type Settings,
} from "../../lib/settings";
import { m } from "../../paraglide/messages";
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
  const next = (value as { language?: unknown }).language ?? language;
  if (!locales.includes(next as Locale)) throw new Error("unknown language");
  return { ...settings, language: next as Locale };
}

/** The JSON schema the editor checks against, with the same limits as the form. */
export function settingsSchema(): object {
  return {
    type: "object",
    additionalProperties: false,
    properties: {
      theme: {
        enum: [...themePreferences],
        default: "system",
        description: m.settings_themeDescription(),
      },
      language: { enum: [...locales], description: m.settings_languageDescription() },
      sidebarWidth: {
        type: "integer",
        minimum: sidebarWidthRange.min,
        maximum: sidebarWidthRange.max,
        default: 248,
        description: m.settings_sidebarWidth(),
      },
      fontSize: {
        type: "integer",
        minimum: fontSizeRange.min,
        maximum: fontSizeRange.max,
        default: 14,
        description: m.settings_fontSizeDescription(),
      },
      clipboardClearSeconds: {
        type: "integer",
        minimum: clipboardClearRange.min,
        maximum: clipboardClearRange.max,
        default: 30,
        description: m.settings_clipboardClearDescription(),
      },
    },
  };
}
