import fc from "fast-check";
import { describe, expect, it } from "vite-plus/test";
import { sidebarWidthRange } from "../../lib/settings";
import { clampSidebarWidth, maxSidebarWidth, pageMinWidth } from "./sidebar-width";

const viewport = fc.integer({ min: 0, max: 4000 });

describe("clampSidebarWidth", () => {
  it("saves a whole width the settings accept and the window has room for", () => {
    fc.assert(
      fc.property(fc.double({ min: -1e4, max: 1e4, noNaN: true }), viewport, (width, view) => {
        const saved = clampSidebarWidth(width, view);
        expect(Number.isInteger(saved)).toBe(true);
        expect(saved).toBeGreaterThanOrEqual(sidebarWidthRange.min);
        expect(saved).toBeLessThanOrEqual(maxSidebarWidth(view));
      }),
    );
  });

  it("keeps a width that already fits", () => {
    fc.assert(
      fc.property(viewport, (view) => {
        const max = maxSidebarWidth(view);
        for (const width of [sidebarWidthRange.min, max]) {
          expect(clampSidebarWidth(width, view)).toBe(width);
        }
      }),
    );
  });
});

describe("maxSidebarWidth", () => {
  it("leaves the page its room while the range allows", () => {
    expect(maxSidebarWidth(pageMinWidth + 300)).toBe(300);
    expect(maxSidebarWidth(0)).toBe(sidebarWidthRange.min);
    expect(maxSidebarWidth(10_000)).toBe(sidebarWidthRange.max);
  });
});
