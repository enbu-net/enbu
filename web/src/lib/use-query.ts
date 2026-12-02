import { useCallback, useEffect, useLayoutEffect, useReducer, useRef } from "react";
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
 * Reads something from the backend whenever key changes (null reads
 * nothing), and again on reload. Only the newest read may land, so an answer
 * for a repository or environment left meanwhile is dropped, and a reload
 * once the component is gone reads nothing.
 */
export function useQuery<T>(key: string | null, load: () => Promise<T>): Query<T> {
  const [state, dispatch] = useReducer(queryReducer<T>, initialQuery);
  const loadRef = useRef(load);
  const keyRef = useRef(key);
  const ticket = useRef(0);
  // Whether the component still shows this query: a reload after it left reads nothing.
  const life = useRef({ alive: false });
  useLayoutEffect(() => {
    loadRef.current = load;
    keyRef.current = key;
  });

  const read = useCallback(async (forKey: string) => {
    const id = ++ticket.current;
    try {
      const data = await loadRef.current();
      if (id === ticket.current) dispatch({ type: "loaded", key: forKey, data });
    } catch (err) {
      if (id === ticket.current) {
        dispatch({ type: "failed", key: forKey, error: toDisplayError(err) });
      }
    }
  }, []);

  useEffect(() => {
    const current = { alive: true };
    life.current = current;
    if (key !== null) void read(key);
    return () => {
      current.alive = false;
    };
  }, [key, read]);

  const reload = useCallback(async () => {
    const current = keyRef.current;
    if (current === null || !life.current.alive) return;
    dispatch({ type: "reloading" });
    await read(current);
  }, [read]);
  const setData = useCallback((data: T) => {
    const current = keyRef.current;
    if (current === null) return;
    ticket.current++;
    dispatch({ type: "loaded", key: current, data });
  }, []);
  const setError = useCallback(
    (error: DisplayError | null) => dispatch({ type: "setError", error }),
    [],
  );

  return {
    data: state.data,
    loading: queryLoading(state, key),
    error: state.error,
    setError,
    reload,
    setData,
  };
}
