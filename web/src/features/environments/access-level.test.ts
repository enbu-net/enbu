import { describe, expect, it } from "vite-plus/test";
import type { MemberInfo } from "../../lib/types";
import { levelChanges, levelOf, type Level } from "./access-level";

const levels: Level[] = ["none", "viewer", "editor"];

describe("levelChanges", () => {
  it("takes the old role before giving the new one, and does nothing for the same level", () => {
    expect(levelChanges("viewer", "editor")).toEqual([
      { role: "viewer", on: false },
      { role: "editor", on: true },
    ]);
    expect(levelChanges("none", "viewer")).toEqual([{ role: "viewer", on: true }]);
    expect(levelChanges("editor", "none")).toEqual([{ role: "editor", on: false }]);
    for (const level of levels) expect(levelChanges(level, level)).toEqual([]);
  });

  it("reaches the level asked for from any level", () => {
    for (const from of levels) {
      for (const to of levels) {
        const roles = new Set<string>(from === "none" ? [] : [from]);
        for (const { role, on } of levelChanges(from, to)) {
          if (on) roles.add(role);
          else roles.delete(role);
        }
        const member = {
          roles: [...roles].map((role) => ({ role, env: "secrets/x" })),
        } as MemberInfo;
        expect(levelOf(member, "secrets/x")).toBe(to);
      }
    }
  });
});
