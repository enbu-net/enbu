import { useRef, useState, useSyncExternalStore } from "react";
import { createAppError, displayError } from "../../lib/app-error";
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
  type DotenvDraft,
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
  const source = useDraftSource(key, () => load(row), desktop);
  const action = useAction();
  const [draft, setDraft] = useState<DraftEntry[]>();
  const [saved, setSaved] = useState<string>();
  const [status, setStatus] = useState<DraftStatus>();
  const sequence = useRef(0);
  const original = source.draft;
  const entries = draft ?? original?.entries ?? [];
  const dirty = draft !== undefined || source.recovered;
  const ready = finalEntries(entries);
  const busy = action.busy || source.loading;
  const canSave = dirty && !busy && !source.error && ready !== undefined && saved === undefined;

  function update(next: DraftEntry[], revision = original?.revision) {
    if (revision === undefined) return;
    setDraft(next);
    if (desktop) {
      const retained = desktop.retain({ revision, entries: next });
      setStatus(retained ? "retained" : "unavailable");
      return;
    }
    if (host !== "vscode") return;
    const snapshot = JSON.stringify({ revision, entries: next });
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
    loading: source.loading,
    saving: action.busy,
    busy,
    saved,
    canSave,
    changed: source.changed,
    review: source.changed && ready ? { file: source.changed.entries, draft: ready } : undefined,
    canRetry: source.canRetry,
    error: source.canRetry ? source.error : (action.error ?? source.error),
    status: status ?? (source.recovered ? "retained" : undefined),
    recovered: source.recovered,
    reload: source.reload,
    resolve: (next: DraftEntry[]) => {
      if (!source.changed) return;
      const revision = source.changed.revision;
      source.resolve({ revision, entries: next });
      action.setError(null);
      update(next, revision);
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
    save: async () => {
      if (!canSave || !original) return;
      const error = await action.run(async () => {
        setSaved(await save(row, original.revision, ready));
        await clearDraft();
      });
      if (error?.code === "dotenv_changed") source.check();
    },
  };
}

function useDraftSource(
  key: string,
  load: () => Promise<DotenvSnapshot>,
  desktop: ReturnType<typeof useDesktopDraft>,
) {
  const query = useQuery(key, async () => {
    if (desktop) {
      // Confirm the current account can still open this file before showing
      // any draft. Keep its original revision for the stale-save check.
      const current = await load();
      const recovered = desktop.read();
      return { draft: recovered ?? startDraft(current), recovered: !!recovered };
    }
    const raw = await exchangeDotenvDraft(key);
    const recovered = typeof raw === "string" ? recoverDraft(raw) : undefined;
    return recovered
      ? { draft: recovered, recovered: true }
      : { draft: startDraft(await load()), recovered: false };
  });
  const original = query.data?.draft;
  const recovered = query.data?.recovered === true;
  const [conflicts, setConflicts] = useState(0);
  const checking = recovered || conflicts > 0;
  const latest = useQuery(
    checking && original ? JSON.stringify([key, original.revision, conflicts]) : null,
    load,
  );
  // useQuery retains its previous data while loading and on failure. Never use
  // that stale snapshot to approve a new revision.
  const checkError = checking ? latest.error : null;
  const current = checking && !latest.loading && !checkError ? latest.data : undefined;
  const changed = current && current.revision !== original?.revision ? current : undefined;
  return {
    draft: original,
    recovered,
    changed,
    loading: query.loading || latest.loading,
    error: checkError ?? query.error ?? (changed ? displayError("dotenv_changed") : null),
    canRetry: !!checkError || !!query.error,
    reload: checkError ? latest.reload : query.reload,
    check: () => setConflicts((count) => count + 1),
    resolve: (draft: DotenvDraft) => {
      query.setData({ draft, recovered: false });
      setConflicts(0);
    },
  };
}
