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
    entries: snapshot.entries.map(({ key, value }, id) => ({
      id,
      key,
      originalKey: key,
      value: value.includes("\r") ? JSON.stringify(value) : value,
      exact: value.includes("\r"),
    })),
  };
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
