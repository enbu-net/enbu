import { useEffect } from "react";

/** A menu that sits at the pointer closes when the page under it moves. */
export function useDismissOnMove(open: boolean, setOpen: (value: null) => void) {
  useEffect(() => {
    if (!open) return;
    const close = () => setOpen(null);
    window.addEventListener("resize", close);
    window.addEventListener("scroll", close, true);
    return () => {
      window.removeEventListener("resize", close);
      window.removeEventListener("scroll", close, true);
    };
  }, [open, setOpen]);
}
