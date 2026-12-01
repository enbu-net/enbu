import type { FilesStatus } from "../../lib/types";
import { m } from "../../paraglide/messages";

/** What each state of a file means, and what the person can do about it. */
export function fileStateLabel(state: string): string {
  switch (state) {
    case "synced":
      return m.files_stateSynced();
    case "changed":
      return m.files_stateChanged();
    case "outdated":
      return m.files_stateOutdated();
    case "diverged":
      return m.files_stateDiverged();
    case "new":
      return m.files_stateNew();
    case "missing":
      return m.files_stateMissing();
    case "untracked":
      return m.files_stateUntracked();
    case "removed":
      return m.files_stateRemoved();
    default:
      return state;
  }
}

/** The files a push sends: those changed in the folder. */
export function changedFiles(status: FilesStatus | null): string[] {
  return (status?.files ?? [])
    .filter((file) => file.state === "changed" || file.state === "diverged")
    .map((file) => file.path);
}

/** Standard base64 of bytes, which AddFile takes. */
export function toBase64(bytes: Uint8Array): string {
  let binary = "";
  for (let i = 0; i < bytes.length; i += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return btoa(binary);
}
