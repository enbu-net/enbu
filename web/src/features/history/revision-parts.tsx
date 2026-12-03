import { History, RotateCcw } from "lucide-react";
import { HStack, VStack, styled } from "styled-system/jsx";
import { Badge, Button, Text } from "../../components/ui";
import type { Diff, HistoryEntry } from "../../lib/types";
import { ListRow } from "../../components/list";
import { m } from "../../paraglide/messages";
import { getLocale } from "../../paraglide/runtime";

function formatTime(timestamp: string): string {
  return new Date(timestamp).toLocaleString(getLocale());
}

/** One revision of the list; every revision but the latest can be restored. */
export function RevisionRow({
  entry,
  latest,
  busy,
  onRestore,
}: {
  entry: HistoryEntry;
  latest: boolean;
  busy: boolean;
  onRestore: () => void;
}) {
  return (
    <ListRow data-testid="history-revision">
      <HStack gap="2" minW="0">
        <History size={15} aria-hidden="true" />
        <Text fontWeight="semibold">{m.history_revision({ index: String(entry.index) })}</Text>
        <Text fontSize="sm" color="fg.muted">
          {formatTime(entry.timestamp)}
        </Text>
        {entry.author !== "" && (
          <Text fontSize="sm" color="fg.muted" truncate>
            {m.history_by({ author: entry.author })}
          </Text>
        )}
        {latest && <Badge size="sm">{m.history_latest()}</Badge>}
      </HStack>
      {!latest && (
        <Button
          size="sm"
          variant="ghost"
          disabled={busy}
          aria-label={`${m.history_restore()}: ${m.history_revision({ index: String(entry.index) })}`}
          onClick={onRestore}
        >
          <RotateCcw size={14} aria-hidden="true" />
          {m.history_restore()}
        </Button>
      )}
    </ListRow>
  );
}

export function RevisionSelect({
  id,
  entries,
  value,
  onChange,
}: {
  id: string;
  entries: HistoryEntry[];
  value: number;
  onChange: (index: number) => void;
}) {
  return (
    <styled.select
      id={id}
      value={value}
      {...selectStyles}
      onChange={(event) => onChange(Number(event.target.value))}
    >
      {entries.map((entry) => (
        <option key={entry.tag} value={entry.index}>
          {m.history_revision({ index: String(entry.index) })}
        </option>
      ))}
    </styled.select>
  );
}

export function DiffView({ diff }: { diff: Diff }) {
  const groups = [
    { sign: "+", label: m.history_added(), keys: diff.added, color: "status.success" },
    { sign: "-", label: m.history_removed(), keys: diff.removed, color: "status.danger" },
    { sign: "~", label: m.history_modified(), keys: diff.modified, color: "fg.default" },
  ].filter((group) => group.keys.length > 0);
  if (groups.length === 0) {
    return <Text color="fg.muted">{m.history_noDifferences()}</Text>;
  }
  return (
    <VStack
      alignItems="stretch"
      gap="1"
      p="3"
      bg="bg.muted"
      borderRadius="lg"
      fontFamily="mono"
      fontSize="sm"
    >
      {groups.flatMap((group) =>
        group.keys.map((key) => (
          <Text key={`${group.sign}${key}`} color={group.color} title={group.label}>
            {group.sign} {key}
          </Text>
        )),
      )}
    </VStack>
  );
}

export const selectStyles = {
  h: "32px",
  px: "2",
  color: "fg.default",
  bg: "bg.muted",
  borderWidth: "1px",
  borderColor: "border.default",
  borderRadius: "md",
  fontSize: "sm",
  // A native select is as wide as its longest option, which may be a
  // 100-character environment name.
  minW: "0",
  maxW: "full",
} as const;
