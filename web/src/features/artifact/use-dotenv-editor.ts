import { useRef, useState, useSyncExternalStore } from "react";
import { createAppError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { dotenvDraftOwner } from "../../lib/dotenv-draft-owner";
import { host } from "../../lib/host";
import type { ArtifactRow, DotenvEntry, DotenvSaveResult, DotenvSnapshot } from "../../lib/types";
import { useSession } from "../../lib/session";
import { useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";
import { exchangeDotenvDraft } from "../../lib/platform";
import { useDesktopDraft } from "./use-desktop-drafts";
import { createCloseGroup } from "./close-gate";
import {
  finalEntries,
  newDraftRow,
  recoverDraft,
  startDraft,
  type DraftEntry,
} from "./dotenv-draft";

const createGate = createCloseGroup(async (open) => {
  if (host === "desktop") await backend.SetDotenvEditorOpen(open);
});

export function useDotenvGuard(onOpen: (open: boolean) => void) {
  const action = useAction();
  const [gate] = useState(createGate);
  useSyncExternalStore(gate.subscribe, gate.getSnapshot);
  return {
    ...action,
    toggle: (open: boolean) =>
      action.run(async () => {
        await gate.set(open);
        onOpen(open);
      }),
  };
}

type DraftStatus = "pending" | "retained" | "unavailable";

export function useDotenvEditor(
  row: ArtifactRow,
  scope: string,
  load: (row: ArtifactRow) => Promise<DotenvSnapshot>,
  save: (row: ArtifactRow, revision: string, entries: DotenvEntry[]) => Promise<DotenvSaveResult>,
  onClose: () => void,
) {
  const key = JSON.stringify([scope, row.id, row.path]);
  const { status: auth, refresh } = useSession();
  const desktop = useDesktopDraft(key);
  const owner = host === "vscode" ? dotenvDraftOwner(auth) : undefined;
  const query = useQuery(key, async () => {
    // Check that the local backend can still read the selected file before
    // asking either in-memory store for a draft.
    const current = await load(row);
    const recovered = desktop?.read() ?? (await readVsCodeDraft(owner, key));
    return { draft: recovered ?? startDraft(current), recovered: !!recovered };
  });
  const action = useAction();
  const [draft, setDraft] = useState<DraftEntry[]>();
  const [saved, setSaved] = useState<DotenvSaveResult>();
  const [status, setStatus] = useState<DraftStatus>();
  const sequence = useRef(0);
  const original = query.data?.draft;
  const entries = draft ?? original?.entries ?? [];
  const dirty = draft !== undefined || query.data?.recovered === true;
  const ready = finalEntries(entries);
  const busy = action.busy || query.loading;

  function update(next: DraftEntry[]) {
    if (!original) return;
    setDraft(next);
    if (desktop) {
      const retained = desktop.retain({ revision: original.revision, entries: next });
      setStatus(retained ? "retained" : "unavailable");
      return;
    }
    if (!owner) {
      if (host === "vscode") setStatus("unavailable");
      return;
    }
    const snapshot = JSON.stringify({ revision: original.revision, entries: next });
    const generation = ++sequence.current;
    setStatus("pending");
    void retain(owner, snapshot, generation);
  }

  async function retain(scopeOwner: string, snapshot: string, generation: number) {
    const ack = await exchangeDotenvDraft(scopeOwner, key, snapshot).catch(() => false);
    if (sequence.current === generation) setStatus(ack === true ? "retained" : "unavailable");
  }

  async function clearDraft() {
    sequence.current++;
    desktop?.clear(entries);
    if (owner && (await exchangeDotenvDraft(owner, key, "")) !== true) {
      throw createAppError("unavailable", { draftAccess: "retry" });
    }
  }

  return {
    entries,
    dirty: dirty && saved === undefined,
    loaded: original !== undefined,
    loading: query.loading,
    saving: action.busy,
    busy,
    saved,
    canSave: dirty && !busy && ready !== undefined && saved === undefined,
    error: action.error ?? query.error,
    status: status ?? (query.data?.recovered ? "retained" : undefined),
    recovered: query.data?.recovered === true,
    reload: query.reload,
    retryRetain: async () => {
      if (!owner || !original || !dirty) return;
      const generation = ++sequence.current;
      setStatus("pending");
      await refresh({ force: true });
      if (sequence.current !== generation) return;
      await retain(owner, JSON.stringify({ revision: original.revision, entries }), generation);
    },
    add: () => update([...entries, newDraftRow(entries)]),
    edit: (id: number, value: Partial<DraftEntry>) =>
      update(entries.map((entry) => (entry.id === id ? { ...entry, ...value } : entry))),
    remove: (id: number) => update(entries.filter((entry) => entry.id !== id)),
    close: () =>
      action.run(async () => {
        if (dirty) await clearDraft();
        onClose();
      }),
    save: () =>
      action.run(async () => {
        if (!original || !ready || !dirty) return;
        setSaved(await save(row, original.revision, ready));
        await clearDraft();
      }),
  };
}

async function readVsCodeDraft(owner: string | undefined, key: string) {
  if (host !== "vscode") return undefined;
  if (!owner) throw createAppError("unavailable", { draftAccess: "retry" });
  const raw = await exchangeDotenvDraft(owner, key);
  if (raw === "") return undefined; // Confirmed absence, never a failed lookup.
  const recovered = typeof raw === "string" ? recoverDraft(raw) : undefined;
  if (!recovered) throw createAppError("unavailable", { draftAccess: "retry" });
  return recovered;
}
