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

type ErrorSource = {
  error: DisplayError | null;
  setError: (error: DisplayError | null) => void;
};

/**
 * One failure for a screen that reads (useQuery) and acts (useAction): the
 * first source's failure, and a dismiss that clears every source.
 */
export function firstError(...sources: ErrorSource[]) {
  return {
    error: sources.find((source) => source.error)?.error ?? null,
    dismiss: () => {
      for (const source of sources) source.setError(null);
    },
  };
}
