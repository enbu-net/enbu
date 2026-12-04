import { useEffect, useRef, useState } from "react";

/**
 * What was copied last: the check mark and the message last a moment, and a
 * new copy restarts them. A change of resetKey (a new value) clears them.
 */
export function useCopied<T extends string>(resetKey: unknown) {
  // The copy remembers the value it was made for, so a new value shows none.
  const [copy, setCopy] = useState<{ what: T; key: unknown } | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  function showCopied(what: T) {
    clearTimeout(timer.current);
    setCopy({ what, key: resetKey });
    timer.current = setTimeout(() => setCopy(null), 2000);
  }
  return { copied: copy && copy.key === resetKey ? copy.what : null, showCopied };
}
