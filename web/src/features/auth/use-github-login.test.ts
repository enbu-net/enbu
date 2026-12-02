import { describe, expect, it } from "vite-plus/test";
import { secondsLeft } from "./use-github-login";

describe("secondsLeft", () => {
  it("rounds up to whole seconds and stops at 0", () => {
    const expires = "2026-01-01T00:00:10.000Z";
    const at = (iso: string) => new Date(iso).getTime();
    expect(secondsLeft(expires, at("2026-01-01T00:00:00.000Z"))).toBe(10);
    expect(secondsLeft(expires, at("2026-01-01T00:00:09.001Z"))).toBe(1);
    expect(secondsLeft(expires, at("2026-01-01T00:00:11.000Z"))).toBe(0);
  });
});
