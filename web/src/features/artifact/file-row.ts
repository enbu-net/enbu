import type { ArtifactRow } from "../../lib/types";

/** A file only another device has written: this checkout has no path for it yet. */
const remoteState = "remote";

/** How a file can be pulled: not at all, to its own path, or to a path the person picks. */
type PullMode = "none" | "direct" | "choosePath";

/**
 * What the screen offers for a file. A remote file whose path is missing or
 * collides with another file's (paths compare case-insensitively) needs a
 * path picked before it can be pulled.
 */
export function fileActions(row: ArtifactRow, duplicates: ReadonlySet<string>) {
  const remote = row.state === remoteState;
  let pull: PullMode = "direct";
  if (row.versions === 0) pull = "none";
  else if (remote && (!row.path || duplicates.has(row.path.toLowerCase()))) pull = "choosePath";
  return {
    removable: !remote,
    editDotenv:
      row.mode === "dotenv" && !remote && row.state !== "unavailable" && row.candidates.length < 2,
    pull,
    /** Several heads were written at once: the person picks one. */
    review: row.candidates.length > 1,
    /** Removing a file others already read stops sharing it, rather than only untracking it. */
    published: (row.base?.length ?? 0) > 0,
  };
}
