import { Box, VStack } from "styled-system/jsx";
import { Text } from "../../components/ui";
import { LanguageSelector } from "../../components/language-selector";
import { ThemeSelector } from "../../components/theme-selector";
import {
  clipboardClearRange,
  fontSizeRange,
  sidebarWidthRange,
  updateSettings,
  type Settings,
} from "../../lib/settings";
import { useSettingsStatus } from "../../lib/use-settings";
import { m } from "../../paraglide/messages";
import { AccountList } from "./account-list";
import { Section } from "./section";
import { Card, Label, NumberSetting, Row } from "./settings-controls";
import { StorageSection } from "./storage-section";
import { UpdateSection } from "./update-section";

/** The settings as a form: accounts, storage, display, security and version. */
export function SettingsForm({
  settings,
  version,
  onAddAccount,
}: {
  settings: Settings;
  version: string;
  onAddAccount: () => void;
}) {
  const { available } = useSettingsStatus();
  return (
    <VStack alignItems="stretch" gap="8">
      <AccountList onAddAccount={onAddAccount} />
      <StorageSection />

      <Section title={m.settings_display()}>
        <Card>
          <Row label={<Label htmlFor="theme-select">{m.theme_label()}</Label>}>
            <ThemeSelector label={false} />
          </Row>
          <Row label={<Label htmlFor="language-select">{m.app_language()}</Label>}>
            <LanguageSelector label={false} />
          </Row>
          <Row label={<Label htmlFor="sidebar-width">{m.settings_sidebarWidth()}</Label>}>
            <NumberSetting
              id="sidebar-width"
              readOnly={!available}
              value={settings.sidebarWidth}
              range={sidebarWidthRange}
              onCommit={(sidebarWidth) => void updateSettings({ sidebarWidth })}
            />
          </Row>
          <Row
            label={<Label htmlFor="font-size">{m.settings_fontSize()}</Label>}
            hint={m.settings_fontSizeHint({ min: fontSizeRange.min, max: fontSizeRange.max })}
          >
            <NumberSetting
              id="font-size"
              readOnly={!available}
              value={settings.fontSize}
              range={fontSizeRange}
              onCommit={(fontSize) => void updateSettings({ fontSize })}
            />
          </Row>
        </Card>
      </Section>

      <Section title={m.settings_security()}>
        <Card>
          <Row
            label={<Label htmlFor="clipboard-clear">{m.settings_clipboardClear()}</Label>}
            hint={m.settings_clipboardClearHint()}
          >
            <NumberSetting
              id="clipboard-clear"
              readOnly={!available}
              value={settings.clipboardClearSeconds}
              range={clipboardClearRange}
              onCommit={(clipboardClearSeconds) => void updateSettings({ clipboardClearSeconds })}
            />
          </Row>
        </Card>
      </Section>

      <Section title={m.settings_about()}>
        <Card>
          <Row label={<Text fontSize="sm">{m.settings_version()}</Text>}>
            <Text fontSize="sm" fontFamily="mono" color="fg.muted">
              {version || "-"}
            </Text>
          </Row>
          <Row label={<Text fontSize="sm">{m.update_title()}</Text>}>
            <Box flex="1" minW="240px">
              <UpdateSection />
            </Box>
          </Row>
        </Card>
      </Section>
    </VStack>
  );
}
