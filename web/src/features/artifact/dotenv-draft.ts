import { isRecord } from "../../lib/guards";
import type { DotenvEntry, DotenvSnapshot } from "../../lib/types";

export type DraftEntry = {
  id: number;
  key: string;
  value: string;
  originalKey?: string;
  exact: boolean;
};
export type DotenvDraft = { revision: string; entries: DraftEntry[] };

export function startDraft(snapshot: DotenvSnapshot): DotenvDraft {
  return {
    revision: snapshot.revision,
    entries: snapshot.entries.map(({ key, value }, id) =>
      draftRow({ key, originalKey: key, value }, id),
    ),
  };
}

function draftRow(entry: DotenvEntry, id: number): DraftEntry {
  const exact = entry.value.includes("\r");
  const row: DraftEntry = {
    id,
    key: entry.key,
    exact,
    value: exact ? JSON.stringify(entry.value) : entry.value,
  };
  if (entry.originalKey !== undefined) row.originalKey = entry.originalKey;
  return row;
}

export type Side = "draft" | "file";
type Pair = {
  id: number;
  draft: DotenvEntry | undefined;
  file: DotenvEntry | undefined;
};

// Recovered drafts have a revision, not a second plaintext copy of their base.
// Compare both complete versions: an absent key could be a deletion or an addition.
export function compareEntries(draft: DotenvEntry[], file: DotenvEntry[]): Pair[] {
  const remaining = new Map(file.map((entry) => [entry.key, entry]));
  const origins = new Set(draft.map((entry) => entry.originalKey));
  const claimed = draft.map((entry) => {
    // A rename claims its original row even if the draft also adds the old name.
    const origin = entry.originalKey ?? (origins.has(entry.key) ? undefined : entry.key);
    const current = origin === undefined ? undefined : remaining.get(origin);
    if (current) remaining.delete(current.key);
    return current;
  });
  const pairs: Pair[] = draft.map((entry, id) => {
    // A row whose origin is gone, such as one renamed the same way in the file
    // too, pairs with the row of its name that no other row claimed.
    const own = claimed[id];
    const current = own ?? remaining.get(entry.key);
    if (current && !own) remaining.delete(current.key);
    return { id, draft: entry, file: current };
  });
  for (const entry of remaining.values()) {
    pairs.push({ id: pairs.length, draft: undefined, file: entry });
  }
  return pairs;
}

export function differs(pair: Pair): boolean {
  return pair.draft?.key !== pair.file?.key || pair.draft?.value !== pair.file?.value;
}

export function resolveEntries(pairs: Pair[], choices: ReadonlyMap<number, Side>) {
  const entries: DraftEntry[] = [];
  const names = new Set<string>();
  for (const pair of pairs) {
    const side = differs(pair) ? choices.get(pair.id) : "file";
    if (!side) return "incomplete";
    const entry = pair[side];
    if (!entry) continue;
    const { key, value } = entry;
    if (names.has(key)) return "duplicate";
    names.add(key);
    // Only a row still on disk can be used as an origin for layout preservation.
    const next = pair.file ? { key, value, originalKey: pair.file.key } : { key, value };
    entries.push(draftRow(next, entries.length));
  }
  return entries;
}

export function finalEntries(entries: DraftEntry[]): DotenvEntry[] | undefined {
  const result: DotenvEntry[] = [];
  for (const entry of entries) {
    const value = entry.exact ? parseJSON(entry.value) : entry.value;
    if (!entry.key || typeof value !== "string") return undefined;
    const { key, originalKey } = entry;
    result.push(originalKey === undefined ? { key, value } : { key, value, originalKey });
  }
  return result;
}

export function newDraftRow(entries: DraftEntry[]): DraftEntry {
  return { id: Math.min(0, ...entries.map(({ id }) => id)) - 1, key: "", value: "", exact: false };
}

export function recoverDraft(raw: string): DotenvDraft | undefined {
  const parsed = parseJSON(raw);
  if (!isRecord(parsed) || typeof parsed.revision !== "string" || !Array.isArray(parsed.entries)) {
    return undefined;
  }
  const input: unknown[] = parsed.entries;
  if (!input.every(isDraftEntry)) return undefined;
  return { revision: parsed.revision, entries: input };
}

function parseJSON(input: string): unknown {
  try {
    return JSON.parse(input);
  } catch {
    return undefined;
  }
}

function isDraftEntry(value: unknown): value is DraftEntry {
  return (
    isRecord(value) &&
    typeof value.id === "number" &&
    typeof value.key === "string" &&
    typeof value.value === "string" &&
    typeof value.exact === "boolean" &&
    (value.originalKey === undefined || typeof value.originalKey === "string")
  );
}
