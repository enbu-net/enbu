import { useEffect, useState } from "react";
import { updateSettings } from "../../lib/settings";
import { useSettings } from "../../lib/use-settings";
import { clampSidebarWidth, maxSidebarWidth } from "./sidebar-width";

/** The sidebar's width: the setting, kept narrow enough to leave the page room. */
export function useSidebarWidth() {
  const { sidebarWidth } = useSettings();
  const [viewportWidth, setViewportWidth] = useState(() => window.innerWidth);
  useEffect(() => {
    const onResize = () => setViewportWidth(window.innerWidth);
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);
  const maxVisibleWidth = maxSidebarWidth(viewportWidth);
  const resize = (width: number) =>
    updateSettings({ sidebarWidth: clampSidebarWidth(width, viewportWidth) });
  return { visibleWidth: Math.min(sidebarWidth, maxVisibleWidth), maxVisibleWidth, resize };
}
