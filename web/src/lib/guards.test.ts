import fc from "fast-check";
import { describe, expect, it } from "vite-plus/test";
import { isOneOf, isRecord } from "./guards";

describe("guards", () => {
  it("isOneOf accepts exactly the listed strings", () => {
    const values = ["a", "b"] as const;
    fc.assert(
      fc.property(fc.anything(), (value) => {
        expect(isOneOf(values, value)).toBe(value === "a" || value === "b");
      }),
    );
  });

  it("isRecord accepts objects but not null or arrays", () => {
    expect(isRecord({})).toBe(true);
    expect(isRecord(null)).toBe(false);
    expect(isRecord([])).toBe(false);
    expect(isRecord("x")).toBe(false);
  });
});
