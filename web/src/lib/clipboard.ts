import { readClipboard, writeClipboard } from "./platform";
import { getSettings, clipboardSettingsAvailable } from "./settings";

let pending: ReturnType<typeof setTimeout> | undefined;

/**
 * Copies a secret value and, after the clipboardClearSeconds setting, clears
 * it from the clipboard unless something else was copied since. Where the
 * clipboard cannot be read back, it is cleared anyway: a secret left behind
 * costs more than a lost clipboard entry. A newer copy replaces the pending
 * clear.
 */
export async function copySecret(value: string, seconds?: number): Promise<void> {
  if (seconds === undefined && !clipboardSettingsAvailable()) {
    throw new Error("device clipboard policy unavailable");
  }
  const timeout = seconds ?? getSettings().clipboardClearSeconds;
  await writeClipboard(value);
  clearTimeout(pending);
  pending = undefined;
  if (timeout <= 0) return;
  pending = setTimeout(() => {
    pending = undefined;
    void clearIfUnchanged(value);
  }, timeout * 1000);
}

async function clearIfUnchanged(value: string) {
  let current: string | undefined;
  try {
    current = await readClipboard();
  } catch {
    current = undefined;
  }
  if (current !== undefined && current !== value) return;
  try {
    await writeClipboard("");
  } catch (err) {
    // A browser refuses clipboard writes while the window is not focused, so
    // this is expected when the person has moved on to another window.
    console.warn("clearing the clipboard failed", err);
  }
}
