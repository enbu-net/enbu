// One of the few files allowed to import an Effect (enbu/no-effect): listening
// to the window is synchronizing with something outside React.
import { useEffect, useEffectEvent } from "react";

type WindowEventOptions = {
  /** Listens only while true. */
  enabled?: boolean;
  /** Listens in the capture phase, so events that do not bubble, such as a scroll inside the page, arrive too. */
  capture?: boolean;
};

/**
 * Calls handler on each type event of the window while the component shows.
 * The newest handler runs, so a caller need not memoize it.
 */
export function useWindowEvent<K extends keyof WindowEventMap>(
  type: K,
  handler: (event: WindowEventMap[K]) => void,
  { enabled = true, capture = false }: WindowEventOptions = {},
) {
  const onEvent = useEffectEvent(handler);
  useEffect(() => {
    if (!enabled) return;
    const listener = (event: WindowEventMap[K]) => onEvent(event);
    window.addEventListener(type, listener, capture);
    return () => window.removeEventListener(type, listener, capture);
  }, [type, enabled, capture]);
}
