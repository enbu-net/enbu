import { useRef, useState, useSyncExternalStore } from "react";
import { createAppError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { host } from "../../lib/host";
import type { ArtifactRow, DotenvEntry, DotenvSnapshot } from "../../lib/types";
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
  save: (row: ArtifactRow, revision: string, entries: DotenvEntry[]) => Promise<string>,
  onClose: () => void,
) {
  const key = JSON.stringify([scope, row.id, row.path]);
  const desktop = useDesktopDraft(key);
  const query = useQuery(key, async () => {
    if (desktop) {
      // Confirm the current account can still open this file before showing
      // any draft. Keep its original revision for the stale-save check.
      const current = await load(row);
      const recovered = desktop.read();
      return { draft: recovered ?? startDraft(current), recovered: !!recovered };
    }
    const raw = await exchangeDotenvDraft(key);
    const recovered = typeof raw === "string" ? recoverDraft(raw) : undefined;
    return recovered
      ? { draft: recovered, recovered: true }
      : { draft: startDraft(await load(row)), recovered: false };
  });
  const action = useAction();
  const [draft, setDraft] = useState<DraftEntry[]>();
  const [saved, setSaved] = useState<string>();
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
    if (host !== "vscode") return;
    const snapshot = JSON.stringify({ revision: original.revision, entries: next });
    const generation = ++sequence.current;
    if (snapshot.length > 2 * 1024 * 1024 || key.length > 16384) {
      setStatus("unavailable");
      return;
    }
    setStatus("pending");
    void retain(snapshot, generation);
  }

  async function retain(snapshot: string, generation: number) {
    const ack = await exchangeDotenvDraft(key, snapshot).catch(() => false);
    if (sequence.current === generation) setStatus(ack === true ? "retained" : "unavailable");
  }

  async function clearDraft() {
    desktop?.clear(entries);
    if (host === "vscode" && (await exchangeDotenvDraft(key, "")) !== true) {
      throw createAppError("internal");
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
