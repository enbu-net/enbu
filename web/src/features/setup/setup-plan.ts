import type { SetupStatus } from "../../lib/types";

/** What installing does now (wininstall.Action in Go). */
export type SetupAction = "install" | "update" | "reinstall" | "downgrade";

const actions: readonly SetupAction[] = ["install", "update", "reinstall", "downgrade"];

function isSetupAction(value: string): value is SetupAction {
  return actions.some((action) => action === value);
}

/** The action a status names; an unknown one is treated as installing again. */
export function setupAction(status: SetupStatus): SetupAction {
  return isSetupAction(status.action) ? status.action : "reinstall";
}

/** Where the setup screen is: deciding, installing, installed, or opening the app. */
export type SetupPhase = "ready" | "installing" | "installed" | "launching";

export type SetupEvent =
  | { type: "install" }
  | { type: "installed" }
  | { type: "failed" }
  | { type: "launch" }
  | { type: "launchFailed" };

/**
 * The setup screen's steps. A failed install goes back to the start, so the
 * person can try again; a failed launch stays installed.
 */
export function setupReducer(phase: SetupPhase, event: SetupEvent): SetupPhase {
  switch (event.type) {
    case "install":
      return phase === "ready" ? "installing" : phase;
    case "installed":
      return phase === "installing" ? "installed" : phase;
    case "failed":
      return phase === "installing" ? "ready" : phase;
    case "launch":
      return phase === "installed" ? "launching" : phase;
    case "launchFailed":
      return phase === "launching" ? "installed" : phase;
  }
}
