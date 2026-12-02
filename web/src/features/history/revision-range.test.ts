import { describe, expect, it } from "vite-plus/test";
import { revisionRange } from "./revision-range";

describe("revisionRange", () => {
  it("compares the newest revision with the one before it", () => {
    expect(revisionRange(5, null)).toEqual({ from: 4, to: 5 });
    expect(revisionRange(1, null)).toEqual({ from: 1, to: 1 });
  });

  it("keeps the picked revisions only while the history keeps its length", () => {
    const picked = { length: 5, from: 1, to: 3 };
    expect(revisionRange(5, picked)).toEqual({ from: 1, to: 3 });
    expect(revisionRange(6, picked)).toEqual({ from: 5, to: 6 });
  });
});
