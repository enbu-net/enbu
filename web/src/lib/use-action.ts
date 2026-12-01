import { useCallback, useState } from "react";
import { toDisplayError, type DisplayError } from "./app-error";

/**
 * Runs a person's action against the backend, one at a time: busy while it
 * runs, and its failure kept as a DisplayError for the screen to show. run
 * resolves to that failure, or null when the action worked, so a caller can
 * react to a specific code.
 */
export function useAction() {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<DisplayError | null>(null);
  const run = useCallback(async (action: () => Promise<void>): Promise<DisplayError | null> => {
    setBusy(true);
    setError(null);
    try {
      await action();
      return null;
    } catch (err) {
      const shown = toDisplayError(err);
      setError(shown);
      return shown;
    } finally {
      setBusy(false);
    }
  }, []);
  return { busy, error, setError, run };
}
