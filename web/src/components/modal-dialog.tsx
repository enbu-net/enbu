import { type ReactNode, type RefObject, useCallback, useRef } from "react";
import { styled } from "styled-system/jsx";

// Safari and WebKitGTK have no closedby yet; there a click on the backdrop is
// detected by position, since the <dialog> is also the target of clicks on its
// own padding.
const supportsClosedBy =
  typeof HTMLDialogElement !== "undefined" && "closedBy" in HTMLDialogElement.prototype;

function nativeDismissal(dismissible: boolean, deferDismiss: boolean) {
  if (!dismissible) return "none";
  return deferDismiss ? "closerequest" : "any";
}

function outside(event: { clientX: number; clientY: number }, dialog: HTMLDialogElement) {
  const r = dialog.getBoundingClientRect();
  return (
    event.clientX < r.left ||
    event.clientX > r.right ||
    event.clientY < r.top ||
    event.clientY > r.bottom
  );
}

/**
 * A modal native <dialog>, shown with showModal() while it is mounted: the
 * browser makes the page inert, keeps focus inside, closes on Esc and returns
 * focus to the control that opened it.
 *
 * dismissible false (while an action runs) keeps Esc and the backdrop from
 * closing it. A dismissible dialog closes from the backdrop too.
 *
 * onClose reports a dialog the browser already closed (Esc, the backdrop), so
 * the parent must stop rendering ModalDialog then: a dialog kept mounted after
 * onClose stays closed and does not show again.
 * With deferDismiss, onClose requests dismissal instead: the dialog stays
 * modal until the parent finishes its work and stops rendering it.
 */
export function ModalDialog({
  labelledBy,
  describedBy,
  dismissible = true,
  deferDismiss = false,
  initialFocusRef,
  returnFocusRef,
  wide = false,
  blur = false,
  onClose,
  children,
}: {
  labelledBy: string;
  describedBy?: string | undefined;
  dismissible?: boolean | undefined;
  /** Keeps the dialog modal until the parent accepts an Escape/backdrop request. */
  deferDismiss?: boolean | undefined;
  /** The control to focus first, when it is not the first one in the dialog. */
  initialFocusRef?: RefObject<HTMLElement | null> | undefined;
  /**
   * Where focus goes after closing, when the control that opened the dialog
   * is gone by then (such as an item of a menu that closed).
   */
  returnFocusRef?: RefObject<HTMLElement | null> | undefined;
  /** 480px wide in place of 440px. */
  wide?: boolean | undefined;
  /** Blurs the page behind the backdrop. */
  blur?: boolean | undefined;
  onClose: () => void;
  children: ReactNode;
}) {
  const pressedOutside = useRef(false);
  // Set while the dialog leaves: the close() that removes it is not the browser's.
  const leaving = useRef(false);

  // A callback ref: it opens the <dialog> as it enters the document, and its
  // cleanup runs while the <dialog> is still there, so close() can return
  // focus to the control that opened it.
  const ref = useCallback(
    (dialog: HTMLDialogElement | null) => {
      if (!dialog) return;
    const returnTo = returnFocusRef?.current;
    if (!dialog.open) dialog.showModal();
    initialFocusRef?.current?.focus();
    leaving.current = false;
    return () => {
      leaving.current = true;
      if (dialog.open) dialog.close();
      returnTo?.focus();
    };
    },
    [initialFocusRef, returnFocusRef],
  );

  return (
    <styled.dialog
      ref={ref}
      onCancel={(event) => {
        if (!dismissible || deferDismiss) event.preventDefault();
        if (dismissible && deferDismiss && event.cancelable) onClose();
      }}
      onClose={(event) => {
        if (leaving.current) return;
        if (deferDismiss) {
          // A non-cancelable native close must leave a visible retry target.
          const dialog = event.currentTarget;
          if (!dialog.open) dialog.showModal();
          if (!dismissible) return;
        }
        onClose();
      }}
      aria-labelledby={labelledBy}
      aria-describedby={describedBy}
      {...({ closedby: nativeDismissal(dismissible, deferDismiss) } as object)}
      onPointerDown={(event) => {
        pressedOutside.current = outside(event, event.currentTarget);
      }}
      onPointerUp={(event) => {
        if (!dismissible || (supportsClosedBy && !deferDismiss)) return;
        // The press and the release both outside, so a text selection that
        // ends on the backdrop does not dismiss.
        if (pressedOutside.current && outside(event, event.currentTarget)) {
          if (deferDismiss) onClose();
          else event.currentTarget.close();
        }
      }}
      w="calc(100% - 2rem)"
      maxW={wide ? "480px" : "440px"}
      maxH="calc(100% - 2rem)"
      m="auto"
      p="5"
      color="fg.default"
      bg="bg.surface"
      borderWidth="1px"
      borderColor="border.default"
      borderRadius="2xl"
      boxShadow="xl"
      overflowY="auto"
      css={{
        // Without both rules, scrolling over the backdrop or inside the dialog
        // scrolls the page behind it.
        "&:modal": { overscrollBehavior: "contain" },
        _backdrop: {
          bg: "bg.backdrop",
          overflow: "hidden",
          overscrollBehavior: "contain",
          backdropFilter: blur ? "blur(4px)" : undefined,
        },
      }}
    >
      {children}
    </styled.dialog>
  );
}
