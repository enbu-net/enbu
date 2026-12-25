import { useSyncExternalStore } from "react";
import { getRequestedSettings, updateSettings } from "../../lib/settings";
import { useSettings } from "../../lib/use-settings";
import { clampSidebarWidth, maxSidebarWidth } from "./sidebar-width";

function subscribeResize(onChange: () => void): () => void {
  window.addEventListener("resize", onChange);
  return () => window.removeEventListener("resize", onChange);
}

function readViewportWidth(): number {
  return window.innerWidth;
}

/** The sidebar's width: the setting, kept narrow enough to leave the page room. */
export function useSidebarWidth() {
  const { sidebarWidth } = useSettings();
  const viewportWidth = useSyncExternalStore(subscribeResize, readViewportWidth);
  const maxVisibleWidth = maxSidebarWidth(viewportWidth);
  const resize = (width: number) =>
    void updateSettings({ sidebarWidth: clampSidebarWidth(width, viewportWidth) });
  const resizeBy = (delta: number) =>
    resize(
      Math.min(getRequestedSettings().sidebarWidth, maxSidebarWidth(readViewportWidth())) + delta,
    );
  return {
    visibleWidth: Math.min(sidebarWidth, maxVisibleWidth),
    maxVisibleWidth,
    resize,
    resizeBy,
  };
}
