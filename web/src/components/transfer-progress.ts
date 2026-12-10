import { Operation, Step, StepStatus, type ProgressStep } from "../lib/types";
import { m } from "../paraglide/messages";

/** The operations the progress modal shows. */
export type TransferOperation =
  | Operation.OpAdd
  | Operation.OpPush
  | Operation.OpPull
  | Operation.OpDelete;

const writeSteps = [Step.StepFetch, Step.StepEncrypt, Step.StepPush];

/** The steps each operation usually goes through, shown while the backend reports none. */
export const fallbackSteps: Record<TransferOperation, Step[]> = {
  [Operation.OpAdd]: writeSteps,
  [Operation.OpPush]: writeSteps,
  [Operation.OpPull]: [Step.StepFetch, Step.StepDecrypt, Step.StepWrite],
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

/** Which way the current step moves data: to the registry, from it, or on this device. */
export type TransferDirection = "upload" | "download" | "local";

/** The label of a step, or "" for a step without one. */
export function stepLabel(step: Step | undefined): string {
  switch (step) {
    case Step.StepFetch:
      return m.transfer_steps_fetch();
    case Step.StepEncrypt:
      return m.transfer_steps_encrypt();
    case Step.StepPush:
      return m.transfer_steps_push();
    case Step.StepDecrypt:
      return m.transfer_steps_decrypt();
    case Step.StepWrite:
      return m.transfer_steps_write();
    case Step.$zero:
    case undefined:
      return "";
  }
}

export function transferTitle(operation: TransferOperation): string {
  switch (operation) {
    case Operation.OpAdd:
      return m.transfer_addTitle();
    case Operation.OpPush:
      return m.transfer_pushTitle();
    case Operation.OpPull:
      return m.transfer_pullTitle();
    case Operation.OpDelete:
      return m.transfer_deleteTitle();
  }
}

export function transferDirection(step: Step | undefined): TransferDirection {
  if (step === Step.StepPush) return "upload";
  if (step === Step.StepFetch) return "download";
  return "local";
}

/** Whether a step works on this device alone (the "local" direction of a known step). */
export function isLocalStep(step: Step | undefined): boolean {
  return step === Step.StepEncrypt || step === Step.StepDecrypt || step === Step.StepWrite;
}
