import { useRef, useState } from "react";
import type { ArtifactRow, DotenvEntry, DotenvSnapshot } from "../../lib/types";
import { useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";

export type DraftEntry = DotenvEntry & { id: number };

export function useDotenvEditor(
  row: ArtifactRow,
  load: (row: ArtifactRow) => Promise<DotenvSnapshot>,
  save: (row: ArtifactRow, revision: string, entries: DotenvEntry[]) => Promise<void>,
  onSaved: () => void,
) {
  const query = useQuery(row.id, () => load(row));
  const action = useAction();
  const [draft, setDraft] = useState<DraftEntry[]>();
  const nextId = useRef(-1);
  const original = query.data;
  const entries =
    draft ??
    original?.entries.map((entry, id) => ({ key: entry.key, value: entry.value, id })) ??
    [];
  const dirty =
    original !== undefined &&
    (entries.length !== original.entries.length ||
      entries.some(
        (entry, i) =>
          entry.key !== original.entries[i]?.key || entry.value !== original.entries[i].value,
      ));
  const busy = action.busy || query.loading;
  const canSave = dirty && !busy && entries.every((entry) => entry.key !== "");
  return {
    entries,
    dirty,
    loaded: original !== undefined,
    loading: query.loading,
    saving: action.busy,
    busy,
    canSave,
    error: action.error ?? query.error,
    reload: query.reload,
    add: () => setDraft([...entries, { id: nextId.current--, key: "", value: "" }]),
    edit: (id: number, value: Partial<DotenvEntry>) =>
      setDraft(entries.map((entry) => (entry.id === id ? { ...entry, ...value } : entry))),
    remove: (id: number) => setDraft(entries.filter((entry) => entry.id !== id)),
    save: () =>
      action.run(async () => {
        if (!original || !canSave) return;
        await save(
          row,
          original.revision,
          entries.map(({ key, value }) => ({ key, value })),
        );
        onSaved();
      }),
  };
}
