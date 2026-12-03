import { describe, expect, it } from "vite-plus/test";
import { initials } from "./initials";

describe("initials", () => {
  it("takes the first letter of the first two words", () => {
    expect(initials("alice@laptop")).toBe("AL");
    expect(initials("sato desktop.local")).toBe("SD");
    expect(initials("山田 太郎")).toBe("山太");
    expect(initials("bob")).toBe("B");
    expect(initials("")).toBe("");
  });
});
