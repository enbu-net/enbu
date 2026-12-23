/** What a store does as its first subscriber arrives and its last one leaves. */
export type StoreLifecycle = {
  /** Starts the work the store's subscribers wait on, such as listening or polling. */
  start?: () => void;
  /** Stops it again; nothing shows the store any more. */
  stop?: () => void;
};

/**
 * A value outside React that components read with useSyncExternalStore. The
 * store's work runs only while someone subscribes: start as the first
 * subscriber arrives, stop as the last leaves.
 */
export function createStore<T extends object>(initial: T, lifecycle: StoreLifecycle = {}) {
  let state = initial;
  const listeners = new Set<() => void>();
  const notify = () => {
    for (const listener of listeners) listener();
  };
  return {
    get: (): T => state,
    /** Replaces the value without telling anyone, for a store nobody watches. */
    reset: (next: T) => {
      state = next;
    },
    set: (patch: Partial<T>) => {
      state = { ...state, ...patch };
      notify();
    },
    watched: (): boolean => listeners.size > 0,
    subscribe: (listener: () => void): (() => void) => {
      listeners.add(listener);
      if (listeners.size === 1) lifecycle.start?.();
      return () => {
        if (!listeners.delete(listener) || listeners.size > 0) return;
        lifecycle.stop?.();
      };
    },
  };
}

/** Listens to type on target while a store is watched, for its lifecycle. */
export function listenWhileWatched<K extends keyof WindowEventMap>(
  target: Window,
  type: K,
  listener: (event: WindowEventMap[K]) => void,
  options?: boolean | AddEventListenerOptions,
): Required<StoreLifecycle> {
  return {
    start: () => target.addEventListener(type, listener, options),
    stop: () => target.removeEventListener(type, listener, options),
  };
}
