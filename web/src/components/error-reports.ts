import { toDisplayError, type DisplayError } from "../lib/app-error";

/**
 * The failure the app shows above every screen, as an external store
 * (useSyncExternalStore): while subscribed it catches what nothing else did,
 * the window's uncaught errors and unhandled rejections.
 */
export function createErrorReports(target: Window = window) {
  let shown: DisplayError | null = null;
  const listeners = new Set<() => void>();
  const report = (value: unknown) => {
    shown = toDisplayError(value);
    for (const listener of listeners) listener();
  };
  const onError = (event: ErrorEvent) => report(event.error);
  const onRejection = (event: PromiseRejectionEvent) => report(event.reason);
  return {
    getSnapshot: () => shown,
    report,
    dismiss: () => {
      shown = null;
      for (const listener of listeners) listener();
    },
    subscribe: (listener: () => void): (() => void) => {
      if (listeners.size === 0) {
        target.addEventListener("error", onError);
        target.addEventListener("unhandledrejection", onRejection);
      }
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
        if (listeners.size > 0) return;
        target.removeEventListener("error", onError);
        target.removeEventListener("unhandledrejection", onRejection);
      };
    },
  };
}
