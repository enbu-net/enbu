import { describe, expect, it } from "vite-plus/test";
import type { ArtifactRow } from "../../lib/types";
import { fileActions } from "./file-row";

const row = (over: Partial<ArtifactRow>): ArtifactRow => ({
  id: "a",
  path: "cert.pem",
  state: "changed",
  versions: 1,
  candidates: [],
  ...over,
});

describe("fileActions", () => {
  it("pulls a local file to its own path and lets it be removed", () => {
    expect(fileActions(row({}), new Set())).toMatchObject({ removable: true, pull: "direct" });
  });

  it("asks for a path when a remote file has none or shares one", () => {
    const remote = row({ state: "remote" });
    expect(fileActions(remote, new Set()).pull).toBe("direct");
    expect(fileActions(remote, new Set(["cert.pem"])).pull).toBe("choosePath");
    expect(fileActions(row({ state: "remote", path: "" }), new Set()).pull).toBe("choosePath");
    expect(fileActions(remote, new Set()).removable).toBe(false);
  });

  it("edits only a tracked dotenv file with no competing heads", () => {
    const mode = "dotenv";
    expect(fileActions(row({ mode }), new Set()).editDotenv).toBe(true);
    expect(fileActions(row({ mode, state: "remote" }), new Set()).editDotenv).toBe(false);
    expect(fileActions(row({ mode, state: "unavailable" }), new Set()).editDotenv).toBe(false);
    const forks = [
      { commit: "one", metadata: null, size: 1 },
      { commit: "two", metadata: null, size: 1 },
    ];
    expect(fileActions(row({ mode, candidates: forks }), new Set()).editDotenv).toBe(false);
    expect(fileActions(row({ mode: "opaque" }), new Set()).editDotenv).toBe(false);
  });

  it("offers nothing to pull before a version exists, and a review for several heads", () => {
    expect(fileActions(row({ versions: 0 }), new Set()).pull).toBe("none");
    const heads = [
      { commit: "x", metadata: null, size: 1 },
      { commit: "y", metadata: null, size: 2 },
    ];
    expect(fileActions(row({ candidates: heads }), new Set()).review).toBe(true);
    expect(fileActions(row({ base: ["x"] }), new Set()).published).toBe(true);
  });
});
