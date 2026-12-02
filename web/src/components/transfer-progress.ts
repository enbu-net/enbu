import { Operation, Step, StepStatus, type ProgressStep } from "../lib/types";

/** The operations the progress modal shows. */
export type TransferOperation =
  | Operation.OpAdd
  | Operation.OpPush
  | Operation.OpPull
  | Operation.OpDelete;

const writeSteps = [Step.StepPullSecrets, Step.StepEncrypt, Step.StepPush];

/** The steps each operation usually goes through, shown while the backend reports none. */
export const fallbackSteps: Record<TransferOperation, Step[]> = {
  [Operation.OpAdd]: writeSteps,
  [Operation.OpPush]: writeSteps,
  [Operation.OpPull]: [Step.StepPullSecrets, Step.StepDecrypt, Step.StepWrite],
  [Operation.OpDelete]: writeSteps,
};

/** What the progress modal shows for one operation (null: none runs). */
export type TransferProgress = {
  operation: TransferOperation | null;
  step: ProgressStep | null;
  done: boolean;
  /** Whether the backend reported a step, which ends the fallback steps. */
  reported: boolean;
  fallbackIndex: number;
};

export type TransferProgressEvent =
  | { type: "start"; operation: TransferOperation | null }
  | { type: "reported"; step: ProgressStep }
  | { type: "tick" };

function fallbackStep(operation: TransferOperation, index: number): ProgressStep {
  return {
    op: operation,
    step: fallbackSteps[operation][index] ?? Step.$zero,
    status: StepStatus.StepStart,
  };
}

/** The progress of an operation that just started: its first fallback step. */
export function startProgress(operation: TransferOperation | null): TransferProgress {
  return {
    operation,
    step: operation === null ? null : fallbackStep(operation, 0),
    done: false,
    reported: false,
    fallbackIndex: 0,
  };
}

/**
 * The backend's progress events win; without them, every tick moves to the
 * next fallback step and stays on the last one.
 */
export function progressReducer(
  state: TransferProgress,
  event: TransferProgressEvent,
): TransferProgress {
  switch (event.type) {
    case "start":
      return startProgress(event.operation);
    case "reported":
      return {
        ...state,
        step: event.step,
        reported: true,
        done: state.done || event.step.status === StepStatus.StepDone,
      };
    case "tick": {
      const { operation, reported, done, fallbackIndex } = state;
      if (operation === null || reported || done) return state;
      if (fallbackIndex >= fallbackSteps[operation].length - 1) return state;
      return {
        ...state,
        step: fallbackStep(operation, fallbackIndex + 1),
        fallbackIndex: fallbackIndex + 1,
      };
    }
  }
}
