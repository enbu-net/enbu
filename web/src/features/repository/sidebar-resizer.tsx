import { useEffect, useState, type RefObject } from "react";
import { styled } from "styled-system/jsx";
import {
  defaultSettings,
  sidebarWidthRange,
  updateSettings,
  useSettings,
} from "../../lib/settings";
import { m } from "../../paraglide/messages";

/** The sidebar's width: the setting, kept narrow enough to leave the page room. */
export function useSidebarWidth() {
  const { sidebarWidth } = useSettings();
  const [viewportWidth, setViewportWidth] = useState(() => window.innerWidth);
  useEffect(() => {
    const onResize = () => setViewportWidth(window.innerWidth);
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);
  const maxVisibleWidth = Math.min(
    sidebarWidthRange.max,
    Math.max(sidebarWidthRange.min, viewportWidth - 520),
  );
  const resize = (width: number) =>
    updateSettings({
      sidebarWidth: Math.min(maxVisibleWidth, Math.max(sidebarWidthRange.min, Math.round(width))),
    });
  return { visibleWidth: Math.min(sidebarWidth, maxVisibleWidth), maxVisibleWidth, resize };
}

/** The edge that resizes the sidebar by pointer or by the arrow, Home and End keys. */
export function SidebarResizer({
  sidebar,
  visibleWidth,
  maxVisibleWidth,
  resize,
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
      tabIndex={0}
      position="absolute"
      right="-4px"
      top="0"
      w="8px"
      h="full"
      cursor="col-resize"
      touchAction="none"
      zIndex="1"
      _hover={{ bg: "border.strong" }}
      _focusVisible={{ outline: "2px solid", outlineColor: "accent.default" }}
      onPointerDown={(event) => {
        if (event.button !== 0) return;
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
        const values: Record<string, number> = {
          ArrowLeft: visibleWidth - 10,
          ArrowRight: visibleWidth + 10,
          Home: sidebarWidthRange.min,
          End: maxVisibleWidth,
        };
        const width = values[event.key];
        if (width === undefined) return;
        event.preventDefault();
        resize(width);
      }}
    />
  );
}
