import { useState, useSyncExternalStore } from "react";
import { toDisplayError, type DisplayError } from "./app-error";

/** What a query last learned: the key it settled for, its data and its failure. */
export type QueryState<T> = {
  settled: string | null;
  data: T | undefined;
  error: DisplayError | null;
  reloading: boolean;
};

export type QueryEvent<T> =
  | { type: "reloading" }
  | { type: "loaded"; key: string; data: T }
  | { type: "failed"; key: string; error: DisplayError }
  | { type: "setError"; error: DisplayError | null };

export const initialQuery: QueryState<never> = {
  settled: null,
  data: undefined,
  error: null,
  reloading: false,
};

/**
 * The pure state of useQuery. A failure keeps the last data, so a screen
 * that polls does not flicker, and a load clears the last failure.
 */
export function queryReducer<T>(state: QueryState<T>, event: QueryEvent<T>): QueryState<T> {
  switch (event.type) {
    case "reloading":
      return { ...state, reloading: true };
    case "loaded":
      return { settled: event.key, data: event.data, error: null, reloading: false };
    case "failed":
      return { ...state, settled: event.key, error: event.error, reloading: false };
    case "setError":
      return { ...state, error: event.error };
  }
}

/** Whether a query for key still waits for its answer. */
export function queryLoading(state: QueryState<unknown>, key: string | null): boolean {
  return key !== null && (state.settled !== key || state.reloading);
}

export type Query<T> = {
  data: T | undefined;
  loading: boolean;
  error: DisplayError | null;
  setError: (error: DisplayError | null) => void;
  /** Loads again; the data and the failure stay until the answer arrives. */
  reload: () => Promise<void>;
  /** Replaces the data with what an action returned; a read still running is dropped. */
  setData: (data: T) => void;
};

/**
 * The reads of one useQuery as an external store. A subscriber watches one
 * key: subscribing reads it, and only the newest read may land, so an answer
 * for a key left meanwhile, or one replaced by setData, is dropped. Without a
 * subscriber, reload reads nothing.
 */
function createQueryStore<T>() {
  let state: QueryState<T> = initialQuery;
  let ticket = 0;
  let watched: { key: string; load: () => Promise<T> } | null = null;
  const listeners = new Set<() => void>();
  const dispatch = (event: QueryEvent<T>) => {
    state = queryReducer(state, event);
    for (const listener of listeners) listener();
  };

  async function read(target: { key: string; load: () => Promise<T> }) {
    const id = ++ticket;
    try {
      const data = await target.load();
      if (id === ticket) dispatch({ type: "loaded", key: target.key, data });
    } catch (err) {
      if (id === ticket) dispatch({ type: "failed", key: target.key, error: toDisplayError(err) });
    }
  }

  return {
    getSnapshot: () => state,
    /** Subscribes listener while key is shown, reading it now (null reads nothing). */
    watch(key: string | null, load: () => Promise<T>, listener: () => void): () => void {
      const target = key === null ? null : { key, load };
      watched = target;
      listeners.add(listener);
      if (target) void read(target);
      return () => {
        listeners.delete(listener);
        if (watched === target) watched = null;
      };
    },
    reload: async () => {
      const target = watched;
      if (!target) return;
      dispatch({ type: "reloading" });
      await read(target);
    },
    setData: (data: T) => {
      if (!watched) return;
      ticket++;
      dispatch({ type: "loaded", key: watched.key, data });
    },
    setError: (error: DisplayError | null) => dispatch({ type: "setError", error }),
  };
}

type QueryStore<T> = ReturnType<typeof createQueryStore<T>>;

function watcher<T>(store: QueryStore<T>, key: string | null, load: () => Promise<T>) {
  return { key, subscribe: (listener: () => void) => store.watch(key, load, listener) };
}

/**
 * Reads something from the backend whenever key changes (null reads
 * nothing), and again on reload. load is taken when key changes, so it must
 * read only what key names.
 */
export function useQuery<T>(key: string | null, load: () => Promise<T>): Query<T> {
  const [store] = useState(createQueryStore<T>);
  const [watching, setWatching] = useState(() => watcher(store, key, load));
  // A new key is a new subscription, which reads it.
  if (watching.key !== key) setWatching(watcher(store, key, load));
  const state = useSyncExternalStore(watching.subscribe, store.getSnapshot);
  return {
    data: state.data,
    loading: queryLoading(state, key),
    error: state.error,
    setError: store.setError,
    reload: store.reload,
    setData: store.setData,
  };
}
