import { useState } from "react";
import { writeClipboard } from "../lib/platform";

/**
 * Copies a value on request and says how it went: copied, or failed (the
 * button stays ready for another try).
 */
export function useCopy(value: string): { copied: boolean; failed: boolean; copy: () => Promise<void> } {
  const [copied, setCopied] = useState(false);
  const [failed, setFailed] = useState(false);
  const copy = async () => {
    try {
      await writeClipboard(value);
      setCopied(true);
      setFailed(false);
    } catch {
      setCopied(false);
      setFailed(true);
    }
  };
  return { copied, failed, copy };
}
