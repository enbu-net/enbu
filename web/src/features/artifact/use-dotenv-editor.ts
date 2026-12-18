import { useRef, useState, useSyncExternalStore } from "react";
import { createAppError, displayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { dotenvDraftOwner } from "../../lib/dotenv-draft-owner";
import { host } from "../../lib/host";
import type { ArtifactRow, DotenvEntry, DotenvSaveResult, DotenvSnapshot } from "../../lib/types";
import { useSession } from "../../lib/session";
import { useAction } from "../../lib/use-action";
import { useQuery, type Query } from "../../lib/use-query";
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
  save: (row: ArtifactRow, revision: string, entries: DotenvEntry[]) => Promise<DotenvSaveResult>,
  onClose: () => void,
) {
  const key = JSON.stringify([scope, row.id, row.path]);
  const { status: auth, refresh } = useSession();
  const desktop = useDesktopDraft(key);
  const owner = host === "vscode" ? dotenvDraftOwner(auth) : undefined;
  const source = useDraftSource(key, () => load(row), desktop, owner);
  const action = useAction();
  const [draft, setDraft] = useState<DraftEntry[]>();
  const [saved, setSaved] = useState<DotenvSaveResult>();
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
    if (!owner) {
      if (host === "vscode") setStatus("unavailable");
      return;
    }
    const snapshot = JSON.stringify({ revision, entries: next });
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

async function readVsCodeDraft(owner: string | undefined, key: string) {
  if (host !== "vscode") return undefined;
  if (!owner) throw createAppError("unavailable", { draftAccess: "retry" });
  const raw = await exchangeDotenvDraft(owner, key);
  if (raw === "") return undefined; // Confirmed absence, never a failed lookup.
  const recovered = typeof raw === "string" ? recoverDraft(raw) : undefined;
  if (!recovered) throw createAppError("unavailable", { draftAccess: "retry" });
  return recovered;
}

type DraftRead = { draft: DotenvDraft; recovered: boolean; current?: DotenvSnapshot };

function useDraftSource(
  key: string,
  load: () => Promise<DotenvSnapshot>,
  desktop: ReturnType<typeof useDesktopDraft>,
  owner: string | undefined,
) {
  const query = useQuery<DraftRead>(key, async () => {
    // A cached draft is not permission to read. Confirm local eligibility
    // before asking either memory store, and reuse that fresh revision.
    const current = await load();
    const recovered = desktop?.read() ?? (await readVsCodeDraft(owner, key));
    return { draft: recovered ?? startDraft(current), recovered: !!recovered, current };
  });
  const original = query.data?.draft;
  const recovered = query.data?.recovered === true;
  const [conflicts, setConflicts] = useState(0);
  const checking = conflicts > 0;
  const latest = useQuery(
    checking && original ? JSON.stringify([key, original.revision, conflicts]) : null,
    load,
  );
  // A failed or pending recheck must never approve a previous snapshot.
  const checkError = checking ? latest.error : null;
  const current = checking ? settledData(latest) : settledData(query)?.current;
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

function settledData<T>(query: Query<T>): T | undefined {
  return query.loading || query.error ? undefined : query.data;
}
