import type { DisplayError } from "../../lib/app-error";

/** The revisions a removal raced, one per line, added to the ones already listed. */
export function addRecoveryTargets(prior: string[], targets: string): string[] {
  return [...new Set([...prior, ...targets.split("\n").filter(Boolean)])];
}

/**
 * The fingerprint this device waits for approval under, or null. Once told it
 * is not a member yet, the device keeps waiting until a check succeeds: a
 * check that fails for another reason, such as the network, keeps it waiting.
 */
export function waitingFingerprint(
  waiting: string | null,
  { error, loading }: { error: DisplayError | null; loading: boolean },
): string | null {
  if (error?.code === "not_member") return error.params.fingerprint ?? "";
  if (!error && !loading) return null;
  return waiting;
}
