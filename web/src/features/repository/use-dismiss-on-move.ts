import { useWindowEvent } from "../../lib/use-window-event";

/** A menu that sits at the pointer closes when the page under it moves. */
export function useDismissOnMove(open: boolean, setOpen: (value: null) => void) {
  const close = () => setOpen(null);
  useWindowEvent("resize", close, { enabled: open });
  useWindowEvent("scroll", close, { enabled: open, capture: true });
}
