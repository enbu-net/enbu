import { useRef, useState } from "react";
import { Braces, ListTree } from "lucide-react";
import { Box, Flex } from "styled-system/jsx";
import { Button, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { SectionHeader } from "../../components/layout";
import { displayError, type DisplayError } from "../../lib/app-error";
import { getSettings, updateSettings } from "../../lib/settings";
import { useRequestedSettings, useSettingsStatus } from "../../lib/use-settings";
import { m } from "../../paraglide/messages";
import { getLocale, setLocale } from "../../paraglide/runtime";
import { SettingsForm } from "./settings-form";
import { SettingsJsonEditor } from "./settings-json-editor";
import { useAppVersion } from "./use-settings-backend";
import {
  type SettingsDocument,
  settingsDocument,
  parseSettingsDocument,
} from "./settings-document";

/**
 * The settings of this app on this device: accounts, display, clipboard and
 * version. Like VS Code, the same settings open as JSON with one button.
 */
export function SettingsPage({ onAddAccount }: { onAddAccount: () => void }) {
  const settings = useRequestedSettings();
  const { saving, available } = useSettingsStatus();
  const [view, setView] = useState<"form" | "json">("form");
  const [draft, setDraft] = useState("");
  const latestDraft = useRef("");
  function changeDraft(value: string) {
    latestDraft.current = value;
    setDraft(value);
  }
  const [error, setError] = useState<DisplayError | null>(null);
  const version = useAppVersion();

  /** Applies the JSON view; returns whether it was valid. */
  async function applyDraft(): Promise<boolean> {
    const submitted = draft;
    let next: SettingsDocument;
    try {
      next = parseSettingsDocument(draft, getLocale());
    } catch (err) {
      // A typo in the JSON is the person's to fix, not an app failure: warn, do not error.
      console.warn("invalid settings", err);
      setError(displayError("invalid_argument"));
      return false;
    }
    setError(null);
    const { language, ...rest } = next;
    if (!(await updateSettings(rest)) || latestDraft.current !== submitted) return false;
    // Switching the language reloads the page, so it goes last.
    if (language !== getLocale()) void setLocale(language);
    return true;
  }

  async function toggleView() {
    if (view === "json") {
      if (await applyDraft()) setView("form");
    } else {
      changeDraft(settingsDocument(getSettings(), getLocale()));
      setError(null);
      setView("json");
    }
  }

  return (
    <Box
      minH="calc(100vh - 72px)"
      px={{ base: "4", md: "7", lg: "12" }}
      py={{ base: "7", lg: "10" }}
      bg="bg.page"
    >
      <Box maxW="760px" mx="auto">
        <SectionHeader title={m.settings_title()}>
          <Flex gap="2" align="center">
            {saving && (
              <Text role="status" fontSize="sm" color="fg.muted">
                {m.settings_saving()}
              </Text>
            )}
            <Button
              size="sm"
              variant="outline"
              aria-pressed={view === "json"}
              disabled={saving || !available}
              onClick={() => void toggleView()}
            >
              {view === "json" ? <ListTree size={15} /> : <Braces size={15} />}
              {view === "json" ? m.settings_openForm() : m.settings_openJson()}
            </Button>
          </Flex>
        </SectionHeader>
        {error && (
          <Box mb="4">
            <ErrorAlert error={error} onDismiss={() => setError(null)} />
          </Box>
        )}
        {view === "json" ? (
          <SettingsJsonEditor
            value={draft}
            onChange={changeDraft}
            onSave={() => void applyDraft()}
            saving={saving || !available}
          />
        ) : (
          <SettingsForm settings={settings} version={version} onAddAccount={onAddAccount} />
        )}
      </Box>
    </Box>
  );
}
