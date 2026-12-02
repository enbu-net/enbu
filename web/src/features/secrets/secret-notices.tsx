import { useId, useState } from "react";
import { Plus } from "lucide-react";
import { Box, styled } from "styled-system/jsx";
import { Button, Input, Text } from "../../components/ui";
import { Notice } from "../../components/notice";
import { WarningList } from "../../components/warning-list";
import type { WrittenFile } from "../../lib/types";
import { m } from "../../paraglide/messages";

export function PullNotice({
  result,
  loading,
  onSave,
  onReplace,
  onDismiss,
}: {
  result: WrittenFile;
  loading: boolean;
  /** Pulls again, saving the files at these new paths. */
  onSave: (paths: string[]) => void;
  /** Pulls again, replacing the files enbu did not write that were in the way. */
  onReplace: () => void;
  onDismiss: () => void;
}) {
  const files = result.files;
  return (
    <Notice onDismiss={onDismiss}>
      {files.written.length > 0 && (
        <Text fontSize="sm">
          {m.dashboard_pullFilesWritten({ paths: files.written.join(", ") })}
        </Text>
      )}
      {files.removed.length > 0 && (
        <Text fontSize="sm">
          {m.dashboard_pullFilesRemoved({ paths: files.removed.join(", ") })}
        </Text>
      )}
      {files.pending.length > 0 && (
        <>
          <Text fontSize="sm">
            {m.dashboard_pullFilesPending({ paths: files.pending.join(", ") })}
          </Text>
          <Button
            size="sm"
            variant="outline"
            loading={loading}
            onClick={() => onSave(files.pending)}
          >
            {m.dashboard_pullFilesSave()}
          </Button>
        </>
      )}
      {files.blocked.length > 0 && (
        <>
          <Text fontSize="sm">
            {m.dashboard_pullFilesBlocked({ paths: files.blocked.join(", ") })}
          </Text>
          <Button size="sm" variant="outline" loading={loading} onClick={onReplace}>
            {m.dashboard_pullFilesReplace()}
          </Button>
        </>
      )}
      <WarningList warnings={files.warnings} />
    </Notice>
  );
}

/** Adds a secret; Enter in either field submits. */
export function AddSecretForm({
  existingKeys,
  onDuplicate,
  onAdd,
}: {
  existingKeys: string[];
  onDuplicate: (key: string) => void;
  /** Resolves true when the secret was added, so the form clears. */
  onAdd: (key: string, value: string) => Promise<boolean>;
}) {
  const [key, setKey] = useState("");
  const [value, setValue] = useState("");
  const [loading, setLoading] = useState(false);
  const keyId = useId();
  const valueId = useId();

  async function submit() {
    const trimmedKey = key.trim();
    if (!trimmedKey || loading) return;
    if (existingKeys.includes(trimmedKey)) {
      onDuplicate(trimmedKey);
      return;
    }
    setLoading(true);
    try {
      if (await onAdd(trimmedKey, value)) {
        setKey("");
        setValue("");
      }
    } finally {
      setLoading(false);
    }
  }

  return (
    <styled.form
      mt="4"
      p="3"
      display="grid"
      gridTemplateColumns={{
        base: "1fr",
        lg: "minmax(160px,.8fr) minmax(220px,1.2fr) auto",
      }}
      gap="2"
      alignItems="end"
      bg="bg.muted"
      borderRadius="lg"
      onSubmit={(event) => {
        event.preventDefault();
        void submit();
      }}
    >
      <Box>
        <styled.label htmlFor={keyId} display="block" mb="1" fontSize="xs" fontWeight="semibold">
          {m.dashboard_key()}
        </styled.label>
        <Input
          id={keyId}
          name="key"
          autoComplete="off"
          spellCheck={false}
          value={key}
          onChange={(event) => setKey(event.target.value)}
        />
      </Box>
      <Box>
        <styled.label htmlFor={valueId} display="block" mb="1" fontSize="xs" fontWeight="semibold">
          {m.dashboard_value()}
        </styled.label>
        <Input
          id={valueId}
          name="value"
          autoComplete="off"
          spellCheck={false}
          value={value}
          onChange={(event) => setValue(event.target.value)}
        />
      </Box>
      <Button type="submit" colorPalette="accent" loading={loading} disabled={!key.trim()}>
        <Plus size={15} />
        {m.dashboard_add()}
      </Button>
    </styled.form>
  );
}
