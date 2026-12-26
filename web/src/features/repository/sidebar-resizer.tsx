import type { RefObject } from "react";
import { styled } from "styled-system/jsx";
import { defaultSettings, sidebarWidthRange } from "../../lib/settings";
import { m } from "../../paraglide/messages";
import type { useSidebarWidth } from "./use-sidebar-width";

/** The edge that resizes the sidebar by pointer or by the arrow, Home and End keys. */
export function SidebarResizer({
  sidebar,
  visibleWidth,
  maxVisibleWidth,
  resize,
  resizeBy,
  available,
}: {
  sidebar: RefObject<HTMLElement | null>;
} & ReturnType<typeof useSidebarWidth>) {
  return (
    <styled.div
      role="separator"
      aria-orientation="vertical"
      aria-label={m.sidebar_resize()}
      aria-controls="repository-sidebar"
      aria-valuemin={sidebarWidthRange.min}
      aria-valuemax={maxVisibleWidth}
      aria-valuenow={visibleWidth}
      tabIndex={available ? 0 : -1}
      aria-disabled={!available}
      position="absolute"
      right="-4px"
      top="0"
      w="8px"
      h="full"
      cursor={available ? "col-resize" : "not-allowed"}
      touchAction="none"
      zIndex="1"
      _hover={{ bg: "border.strong" }}
      _focusVisible={{ outline: "2px solid", outlineColor: "accent.default" }}
      onPointerDown={(event) => {
        if (!available || event.button !== 0) return;
        event.preventDefault();
        event.currentTarget.setPointerCapture(event.pointerId);
      }}
      onPointerMove={(event) => {
        if (event.currentTarget.hasPointerCapture(event.pointerId))
          resize(event.clientX - (sidebar.current?.getBoundingClientRect().left ?? 0));
      }}
      onPointerUp={(event) => {
        if (event.currentTarget.hasPointerCapture(event.pointerId))
          event.currentTarget.releasePointerCapture(event.pointerId);
      }}
      onDoubleClick={() => resize(defaultSettings.sidebarWidth)}
      onKeyDown={(event) => {
        if (!available) return;
        switch (event.key) {
          case "ArrowLeft":
            resizeBy(-10);
            break;
          case "ArrowRight":
            resizeBy(10);
            break;
          case "Home":
            resize(sidebarWidthRange.min);
            break;
          case "End":
            resize(maxVisibleWidth);
            break;
          default:
            return;
        }
        event.preventDefault();
      }}
    />
  );
}
