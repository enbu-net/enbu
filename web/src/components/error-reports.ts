import { toDisplayError, type DisplayError } from "../lib/app-error";
import { createStore, listenWhileWatched } from "../lib/store";

/**
 * The failure the app shows above every screen, as an external store
 * (useSyncExternalStore): while subscribed it catches what nothing else did,
 * the window's uncaught errors and unhandled rejections.
 */
export function createErrorReports(target: Window = window) {
  const store = createStore<{ shown: DisplayError | null }>({ shown: null }, {
    start: () => {
      errors.start();
      rejections.start();
    },
    stop: () => {
      errors.stop();
      rejections.stop();
    },
  });
  const report = (value: unknown) => store.set({ shown: toDisplayError(value) });
  const errors = listenWhileWatched(target, "error", (event) => report(event.error));
  const rejections = listenWhileWatched(target, "unhandledrejection", (event) =>
    report(event.reason),
  );
  return {
    getSnapshot: () => store.get().shown,
    report,
    dismiss: () => store.set({ shown: null }),
    subscribe: store.subscribe,
  };
}
