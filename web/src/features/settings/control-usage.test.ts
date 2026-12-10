import { describe, expect, it } from "vite-plus/test";
import { usagePercent } from "./control-usage";

describe("usagePercent", () => {
  it("takes the larger share of either limit", () => {
    expect(
      usagePercent({
        controls: 8000,
        max_controls: 10000,
        bytes: 1,
        max_bytes: 100,
        near_limit: true,
      }),
    ).toBe(80);
    expect(
      usagePercent({
        controls: 1,
        max_controls: 10000,
        bytes: 50,
        max_bytes: 100,
        near_limit: false,
      }),
    ).toBe(50);
  });
  it("reads an unknown limit as nothing used", () => {
    expect(
      usagePercent({ controls: 3, max_controls: 0, bytes: 3, max_bytes: 0, near_limit: false }),
    ).toBe(0);
  });
});
