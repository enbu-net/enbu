import { type RefObject, useEffect, useEffectEvent, useLayoutEffect, useRef } from "react";
import { Trash2 } from "lucide-react";
import { Box } from "styled-system/jsx";
import { Button } from "../../components/ui";
import { m } from "../../paraglide/messages";

/**
 * The right-click menu of a repository. A manual popover stays open when
 * WebKit releases the right button after contextmenu; later outside presses
 * and Escape dismiss it. The context menu key and Shift+F10 also open it.
 */
function noop(): void {}

export function RepositoryContextMenu({
  x,
  y,
  removing,
  returnFocusRef,
  onDismiss = noop,
  onRemove,
}: {
  x: number;
  y: number;
  removing: boolean;
  /** Where focus goes when the menu closes without an action. */
  returnFocusRef?: RefObject<HTMLElement | null>;
  onDismiss?: () => void;
  onRemove: () => void | Promise<void>;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const handleDismiss = useEffectEvent(() => onDismiss());

  useLayoutEffect(() => {
    const menu = ref.current;
    if (!menu) return;
    const state = { shown: true };
    const onToggle = (event: Event) => {
      if (!("newState" in event) || event.newState !== "closed") return;
      state.shown = false;
      if (menu.contains(document.activeElement) || document.activeElement === document.body) {
        returnFocusRef?.current?.focus();
      }
      handleDismiss();
    };
    const onPointerDown = (event: PointerEvent) => {
      if (!(event.target instanceof Node) || !menu.contains(event.target)) menu.hidePopover();
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      menu.hidePopover();
    };
    menu.addEventListener("toggle", onToggle);
    document.addEventListener("pointerdown", onPointerDown, true);
    document.addEventListener("keydown", onKeyDown);
    menu.showPopover();
    menu.querySelector("button")?.focus();
    return () => {
      menu.removeEventListener("toggle", onToggle);
      document.removeEventListener("pointerdown", onPointerDown, true);
      document.removeEventListener("keydown", onKeyDown);
      if (state.shown) menu.hidePopover();
    };
  }, [returnFocusRef]);

  return (
    <Box
      ref={ref}
      popover="manual"
      aria-label={m.sidebar_repositoryOptions()}
      position="fixed"
      inset="auto"
      m="0"
      style={{ left: x, top: y }}
      minW="168px"
      p="1"
      color="fg.default"
      bg="bg.surface"
      borderWidth="1px"
      borderColor="border.default"
      borderRadius="lg"
      boxShadow="dropdown"
    >
      <Button
        type="button"
        variant="ghost"
        w="full"
        justifyContent="start"
        color="status.danger"
        loading={removing}
        onClick={() => void onRemove()}
      >
        <Trash2 size={15} aria-hidden="true" />
        {m.sidebar_remove()}
      </Button>
    </Box>
  );
}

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
