import { sidebarWidthRange } from "../../lib/settings";

/** How much of the window the page beside the sidebar keeps. */
export const pageMinWidth = 520;

/** The widest the sidebar may show in a window this wide: the setting's range, leaving the page room. */
export function maxSidebarWidth(viewportWidth: number): number {
  return Math.min(
    sidebarWidthRange.max,
    Math.max(sidebarWidthRange.min, viewportWidth - pageMinWidth),
  );
}

/** The width a resize to width saves: whole pixels within the range and the window's room. */
export function clampSidebarWidth(width: number, viewportWidth: number): number {
  return Math.min(
    maxSidebarWidth(viewportWidth),
    Math.max(sidebarWidthRange.min, Math.round(width)),
  );
}
