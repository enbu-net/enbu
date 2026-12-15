import { type RefObject, useCallback, useRef } from "react";
import { Trash2 } from "lucide-react";
import { Box } from "styled-system/jsx";
import { Button } from "../../components/ui";
import { m } from "../../paraglide/messages";

function noop(): void {}

/**
 * The right-click menu of a repository. A manual popover stays open when
 * WebKit releases the right button after contextmenu; later outside presses
 * and Escape dismiss it. The context menu key and Shift+F10 also open it.
 */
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
  const shown = useRef(false);
  // Set while the menu leaves: the hide that removes it is not a dismissal.
  const leaving = useRef(false);

  // A callback ref: the popover shows as the menu enters the document and
  // hides as it leaves.
  const ref = useCallback((menu: HTMLDivElement | null) => {
    if (!menu) return;
    const onPointerDown = (event: PointerEvent) => {
      if (!(event.target instanceof Node) || !menu.contains(event.target)) menu.hidePopover();
    };
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      menu.hidePopover();
    };
    document.addEventListener("pointerdown", onPointerDown, true);
    document.addEventListener("keydown", onKeyDown);
    leaving.current = false;
    // A menu that sits at the pointer closes when the page under it moves.
    const onMove = () => menu.hidePopover();
    window.addEventListener("resize", onMove);
    window.addEventListener("scroll", onMove, true);
    menu.showPopover();
    shown.current = true;
    menu.querySelector("button")?.focus();
    return () => {
      document.removeEventListener("pointerdown", onPointerDown, true);
      document.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("resize", onMove);
      window.removeEventListener("scroll", onMove, true);
      leaving.current = true;
      if (shown.current) menu.hidePopover();
    };
  }, []);

  return (
    <Box
      ref={ref}
      onToggle={(event) => {
        if (event.newState !== "closed" || leaving.current) return;
        shown.current = false;
        const menu = event.currentTarget;
        if (menu.contains(document.activeElement) || document.activeElement === document.body) {
          // The page may have scrolled the row away: return focus without scrolling back.
          returnFocusRef?.current?.focus({ preventScroll: true });
        }
        onDismiss();
      }}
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
