import { createContext, useContext } from "react";
import { dotenvDraftOwner } from "../../lib/dotenv-draft-owner";
import { host } from "../../lib/host";
import { useSession } from "../../lib/session";
import type { DotenvDraft, DraftEntry } from "./dotenv-draft";

// Owned by the home screen, not a module singleton. Sign-in temporarily
// replaces the file list, but leaving the screen drops the whole store.
export const DesktopDrafts = createContext<Map<string, DotenvDraft> | null>(null);

export function useDesktopDraft(file: string) {
  const drafts = useContext(DesktopDrafts);
  const { repo, status } = useSession();
  const owner = dotenvDraftOwner(status);
  if (host !== "desktop" || !drafts || !owner) return;
  const key = JSON.stringify([owner, repo?.storage, file]);
  return {
    read: () => drafts.get(key),
    retain: (draft: DotenvDraft) => {
      // Never evict a different unsaved file, or restore an older edit if
      // the current one no longer fits.
      if (
        JSON.stringify(draft).length > 2 * 1024 * 1024 ||
        (drafts.size >= 8 && !drafts.has(key))
      ) {
        drafts.delete(key);
        return false;
      }
      drafts.set(key, draft);
      return true;
    },
    clear: (saved: DraftEntry[]) => {
      // An old save can finish after a newer editor has replaced its draft.
      if (drafts.get(key)?.entries === saved) drafts.delete(key);
    },
  };
}
