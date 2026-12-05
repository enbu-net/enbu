import { useEffect, useReducer } from "react";
import { onProgress } from "../lib/platform";
import { progressReducer, startProgress, type TransferOperation } from "./transfer-progress";

/** How often a fallback step follows the last, in milliseconds. */
const fallbackInterval = 1200;

/**
 * The backend's progress events for an operation; without them, the steps the
 * operation usually goes through, one every 1.2 seconds.
 */
export function useTransferProgress(open: boolean, operation: TransferOperation | null) {
  const current = open ? operation : null;
  const [state, dispatch] = useReducer(progressReducer, current, startProgress);
  // A new operation starts over, during the render that shows it.
  if (state.operation !== current) dispatch({ type: "start", operation: current });

  useEffect(() => {
    if (current === null) return;
    const unsubscribe = onProgress((step) => dispatch({ type: "reported", step }));
    const timer = setInterval(() => dispatch({ type: "tick" }), fallbackInterval);
    return () => {
      unsubscribe();
      clearInterval(timer);
    };
  }, [current]);

  return { currentStep: state.step, isDone: state.done };
}
