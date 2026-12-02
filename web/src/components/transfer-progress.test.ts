import fc from "fast-check";
import { describe, expect, it } from "vite-plus/test";
import {
  fallbackSteps,
  progressReducer,
  startProgress,
  type TransferOperation,
  type TransferProgressEvent,
} from "./transfer-progress";

const operations: TransferOperation[] = ["add", "push", "pull", "delete"];

describe("progressReducer", () => {
  it("starts on the first fallback step, or nothing without an operation", () => {
    expect(startProgress("pull").step).toEqual({ op: "pull", step: "pull_secrets", status: "start" });
    expect(startProgress(null).step).toBeNull();
  });

  it("walks the fallback steps and stays on the last", () => {
    const ticks = Array.from({ length: 10 }, (): TransferProgressEvent => ({ type: "tick" }));
    const state = ticks.reduce(progressReducer, startProgress("push"));
    expect(state.step?.step).toBe("push");
    expect(state.fallbackIndex).toBe(fallbackSteps.push.length - 1);
  });

  it("follows only the backend once it reports, and stays done", () => {
    const event = fc.oneof(
      fc.constant<TransferProgressEvent>({ type: "tick" }),
      fc
        .record({ step: fc.constantFrom("encrypt", "push"), status: fc.constantFrom("start", "done") })
        .map<TransferProgressEvent>(({ step, status }) => ({
          type: "reported",
          step: { op: "push", step, status },
        })),
    );
    fc.assert(
      fc.property(fc.constantFrom(...operations), fc.array(event), (operation, events) => {
        const state = events.reduce(progressReducer, startProgress(operation));
        const reports = events.filter((e) => e.type === "reported");
        // The last report, when there is one, names the step shown.
        const last = reports.at(-1);
        expect(last ? state.step : null).toBe(last?.step ?? null);
        expect(state.done).toBe(reports.some((e) => e.step.status === "done"));
      }),
    );
  });
});
