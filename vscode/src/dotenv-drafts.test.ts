import { describe, expect, it } from "vite-plus/test";
import { DotenvDrafts } from "./dotenv-drafts";

describe("in-memory dotenv drafts", () => {
  it("recovers the exact session draft after closing a panel and clears it explicitly", () => {
    const host = new DotenvDrafts();
    expect(host.exchange("workspace-one", "{fixture}")).toBe(true);
    expect(host.exchange("other-workspace", undefined)).toBe("");
    expect(host.exchange("workspace-one", undefined)).toBe("{fixture}");
    expect(new DotenvDrafts().exchange("workspace-one", undefined)).toBe("");
    expect(host.exchange("workspace-one", "")).toBe(true);
    expect(host.exchange("workspace-one", undefined)).toBe("");
  });

  it("allows replacements but never evicts another acknowledged draft when full", () => {
    const host = new DotenvDrafts();
    for (let i = 0; i < 8; i++) expect(host.exchange(String(i), "fixture")).toBe(true);
    expect(host.exchange("overflow", "fixture")).toBe(false);
    expect(host.exchange("0", "updated fixture")).toBe(true);
    expect(host.exchange("0", undefined)).toBe("updated fixture");
    expect(host.exchange("1", undefined)).toBe("fixture");
  });
});
