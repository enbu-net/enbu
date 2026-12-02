import fc from "fast-check";
import { describe, expect, it } from "vite-plus/test";
import { createAppError, toDisplayError } from "../../lib/app-error";
import { addRecoveryTargets, waitingFingerprint } from "./dashboard-state";

describe("addRecoveryTargets", () => {
  it("lists every target once, keeping the order they came in", () => {
    fc.assert(
      fc.property(
        fc.array(fc.constantFrom("a 1", "b 2", "c 3")),
        fc.array(fc.constantFrom("a 1", "d 4")),
        (prior, added) => {
          const once = [...new Set(prior)];
          expect(addRecoveryTargets(once, added.join("\n"))).toEqual([
            ...new Set([...once, ...added]),
          ]);
        },
      ),
    );
  });
});

describe("waitingFingerprint", () => {
  const notMember = toDisplayError(createAppError("not_member", { fingerprint: "ab:cd" }));
  const network = toDisplayError(createAppError("internal"));

  it("waits once told this device is not a member, and through other failures", () => {
    expect(waitingFingerprint(null, { error: notMember, loading: false })).toBe("ab:cd");
    expect(waitingFingerprint("ab:cd", { error: network, loading: false })).toBe("ab:cd");
    expect(waitingFingerprint("ab:cd", { error: null, loading: true })).toBe("ab:cd");
  });

  it("stops waiting when a check succeeds", () => {
    expect(waitingFingerprint("ab:cd", { error: null, loading: false })).toBeNull();
  });
});
