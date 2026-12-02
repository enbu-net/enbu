import fc from "fast-check";
import { describe, expect, it } from "vite-plus/test";
import type { AuthStatus } from "../../lib/types";
import { accountRows } from "./accounts";

const status = (username: string, accounts: string[]) =>
  ({
    authenticated: username !== "",
    username,
    accounts,
    workspace_configured: false,
  }) as AuthStatus;

describe("accountRows", () => {
  it("lists the account in use first, then the others newest first", () => {
    expect(accountRows(status("b", ["a", "b", "c"])).rows).toEqual(["b", "c", "a"]);
  });

  it("marks a token account that has no entry", () => {
    expect(accountRows(status("env", ["a"]))).toMatchObject({
      rows: ["env", "a"],
      fromEnvironment: true,
    });
    expect(accountRows(null)).toEqual({ current: "", rows: [], fromEnvironment: false });
  });

  it("lists every saved account exactly once", () => {
    fc.assert(
      fc.property(
        fc.uniqueArray(fc.constantFrom("a", "b", "c", "d")),
        fc.constantFrom("", "a", "x"),
        (accounts, user) => {
          const { rows } = accountRows(status(user, accounts));
          expect(new Set(rows).size).toBe(rows.length);
          for (const account of accounts) expect(rows).toContain(account);
        },
      ),
    );
  });
});
