import { useReducer } from "react";
import { backend } from "../../lib/backend";
import type { SetupStatus } from "../../lib/types";
import { firstError, useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";
import { setupReducer } from "./setup-plan";

/**
 * The setup program: what installing would do, installing, and opening the
 * installed app (which closes the setup program).
 */
export function useSetup() {
  const status = useQuery<SetupStatus>("setup-status", () => backend.GetSetupStatus());
  const [phase, dispatch] = useReducer(setupReducer, "ready");
  const action = useAction();

  const install = async () => {
    dispatch({ type: "install" });
    const failed = await action.run(async () => {
      status.setData(await backend.InstallApp());
    });
    dispatch({ type: failed ? "failed" : "installed" });
  };

  const launch = async () => {
    dispatch({ type: "launch" });
    const failed = await action.run(() => backend.LaunchInstalledApp());
    if (failed) dispatch({ type: "launchFailed" });
  };

  const error = firstError(status, action);
  return {
    status: status.data,
    loading: status.loading,
    phase,
    error: error.error,
    dismissError: error.dismiss,
    install,
    launch,
  };
}
