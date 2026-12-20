import fc from "fast-check";
import { describe, expect, it } from "vite-plus/test";
import type { SetupStatus } from "../../lib/types";
import { setupAction, setupReducer, type SetupEvent, type SetupPhase } from "./setup-plan";

function status(action: string): SetupStatus {
  return {
    action,
    directory: "C:\\enbu",
    installed: false,
  };
}

describe("setupAction", () => {
  it("reads the action the backend names", () => {
    for (const action of ["install", "update", "reinstall", "downgrade"] as const) {
      expect(setupAction(status(action))).toBe(action);
    }
  });

  it("treats an unknown action as installing again", () => {
    expect(setupAction(status(""))).toBe("reinstall");
    expect(setupAction(status("format-disk"))).toBe("reinstall");
  });
});

describe("setupReducer", () => {
  it("installs, then opens the app right away", () => {
    let phase: SetupPhase = "ready";
    phase = setupReducer(phase, { type: "install" });
    expect(phase).toBe("installing");
    phase = setupReducer(phase, { type: "installed" });
    expect(phase).toBe("launching");
  });

  it("opens the app again after a failed launch", () => {
    expect(setupReducer("installed", { type: "launch" })).toBe("launching");
  });

  it("goes back to the start after a failed install, and stays installed after a failed launch", () => {
    expect(setupReducer("installing", { type: "failed" })).toBe("ready");
    expect(setupReducer("launching", { type: "launchFailed" })).toBe("installed");
  });

  it("never leaves the installed phases for the start", () => {
    const events = fc.constantFrom<SetupEvent>(
      { type: "install" },
      { type: "installed" },
      { type: "failed" },
      { type: "launch" },
      { type: "launchFailed" },
    );
    fc.assert(
      fc.property(fc.array(events), (sequence) => {
        let phase: SetupPhase = "installed";
        for (const event of sequence) {
          phase = setupReducer(phase, event);
          expect(["installed", "launching"]).toContain(phase);
        }
      }),
    );
  });
});
