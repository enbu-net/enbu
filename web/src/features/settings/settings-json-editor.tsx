import { Box, Flex, styled } from "styled-system/jsx";
import { Button, Text } from "../../components/ui";
import { m } from "../../paraglide/messages";

/**
 * Edits the settings as JSON, like VS Code's settings.json: a plain text
 * area, checked by the settings screen when it saves (the button or
 * Ctrl/Cmd + S).
 */
export function SettingsJsonEditor({
  value,
  onChange,
  onSave,
  saving,
}: {
  value: string;
  onChange: (value: string) => void;
  onSave: () => void;
  saving: boolean;
}) {
  return (
    <styled.form
      overflow="hidden"
      borderWidth="1px"
      borderColor="editor.border"
      borderRadius="lg"
      bg="editor.bg"
      onSubmit={(event) => {
        event.preventDefault();
        if (!saving) onSave();
      }}
    >
      <Flex
        minH="40px"
        align="center"
        px="3.5"
        bg="editor.surface"
        borderBottomWidth="1px"
        borderColor="editor.border"
      >
        <styled.label htmlFor="settings-json" fontFamily="mono" fontSize="2xs" color="editor.muted">
          settings.json
        </styled.label>
      </Flex>
      <styled.textarea
        id="settings-json"
        value={value}
        readOnly={saving}
        spellCheck={false}
        autoComplete="off"
        display="block"
        w="full"
        h="360px"
        p="3.5"
        resize="vertical"
        bg="editor.bg"
        color="editor.fg"
        fontFamily="mono"
        fontSize="sm"
        lineHeight="1.6"
        tabSize={2}
        _focusVisible={{
          outline: "2px solid",
          outlineColor: "editor.accent",
          outlineOffset: "-2px",
        }}
        onChange={(event) => onChange(event.target.value)}
        onKeyDown={(event) => {
          if ((event.ctrlKey || event.metaKey) && event.key === "s") {
            event.preventDefault();
            if (!saving) onSave();
          }
        }}
      />
      <Box
        display="flex"
        minH="42px"
        alignItems="center"
        justifyContent="space-between"
        px="3"
        borderTopWidth="1px"
        borderColor="editor.border"
        bg="editor.surface"
      >
        <Text color="editor.muted" fontSize="2xs">
          Ctrl/Cmd + S
        </Text>
        <Button type="submit" size="xs" colorPalette="accent" disabled={saving}>
          {m.config_save()}
        </Button>
      </Box>
    </styled.form>
  );
}
