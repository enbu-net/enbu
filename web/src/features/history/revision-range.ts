/** The two revisions a person picked to compare, for a history of length entries. */
export type RevisionRange = { length: number; from: number; to: number };

/**
 * The revisions to compare: the ones picked while the history keeps the
 * length they were picked for, else the newest revision against the one
 * before it. Revisions count from 1.
 */
export function revisionRange(length: number, picked: RevisionRange | null) {
  if (picked && picked.length === length) return { from: picked.from, to: picked.to };
  return { from: Math.max(1, length - 1), to: length };
}
