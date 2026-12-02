import { FileCondition, type FilesStatus } from "../../lib/types";
import { m } from "../../paraglide/messages";

/** What each state of a file means, and what the person can do about it. */
export function fileStateLabel(state: FileCondition): string {
  switch (state) {
    case FileCondition.FileSynced:
      return m.files_stateSynced();
    case FileCondition.FileChanged:
      return m.files_stateChanged();
    case FileCondition.FileOutdated:
      return m.files_stateOutdated();
    case FileCondition.FileDiverged:
      return m.files_stateDiverged();
    case FileCondition.FileNew:
      return m.files_stateNew();
    case FileCondition.FileMissing:
      return m.files_stateMissing();
    case FileCondition.FileUntracked:
      return m.files_stateUntracked();
    case FileCondition.FileRemoved:
      return m.files_stateRemoved();
    case FileCondition.$zero:
      return state;
  }
}

/** The files a push sends: those changed in the folder. */
export function changedFiles(status: FilesStatus | null): string[] {
  return (status?.files ?? []).filter((file) => file.pushable).map((file) => file.path);
}

/** Standard base64 of bytes, which AddFile takes. */
export function toBase64(bytes: Uint8Array): string {
  let binary = "";
  for (let i = 0; i < bytes.length; i += 0x8000) {
    binary += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  }
  return btoa(binary);
}
