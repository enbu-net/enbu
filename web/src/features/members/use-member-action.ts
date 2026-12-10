import { useState } from "react";
import { useAction } from "../../lib/use-action";

/**
 * Runs a member change from a dialog. The dialog closes whether or not the
 * change worked; a failure is shown in the panel, so the admin starts again
 * from a fresh list instead of retrying on a stale dialog. A change whose
 * re-encryption stopped part way is finished by running it again, which
 * re-encrypts only what is left.
 */
export function useMemberAction(onErrorDismiss: () => void) {
  const { busy, error: actionError, setError, run: act } = useAction();
  const [retry, setRetry] = useState<(() => Promise<void>) | null>(null);
  async function run(action: () => Promise<void>, close: () => void) {
    setRetry(null);
    const failed = await act(action);
    if (failed?.code === "reencrypt_incomplete") setRetry(() => action);
    close();
  }
  function dismiss() {
    setError(null);
    setRetry(null);
    onErrorDismiss();
  }
  return { busy, actionError, retry, run, dismiss };
}
