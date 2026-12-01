import { describe, expect, it, vi } from "vite-plus/test";
import { act } from "react-dom/test-utils";
import { createAppError, toDisplayError } from "./app-error";
import { renderHook, setupDom } from "../test/dom";
import { firstError, useAction } from "./use-action";

setupDom();

const harness = () => renderHook(useAction);

describe("useAction", () => {
  it("is busy while the action runs and resolves null when it works", async () => {
    const action = harness();
    let finish = () => {};
    let result: Promise<unknown> = Promise.resolve();
    act(() => {
      result = action().run(() => new Promise<void>((resolve) => (finish = resolve)));
    });
    expect(action().busy).toBe(true);
    await act(async () => {
      finish();
      expect(await result).toBeNull();
    });
    expect(action().busy).toBe(false);
    expect(action().error).toBeNull();
  });

  it("keeps the failure as a display error and resolves to it", async () => {
    const action = harness();
    let shown: unknown;
    await act(async () => {
      shown = await action().run(() => Promise.reject(createAppError("conflict")));
    });
    expect(action().error?.code).toBe("conflict");
    expect(shown).toBe(action().error);
    expect(action().busy).toBe(false);
  });

  it("clears the last failure when the next action starts", async () => {
    const action = harness();
    await act(async () => {
      await action().run(() => Promise.reject(createAppError("conflict")));
    });
    await act(async () => {
      await action().run(async () => {});
    });
    expect(action().error).toBeNull();
  });
});

describe("firstError", () => {
  it("shows the first failure and dismisses them all", () => {
    const conflict = toDisplayError(createAppError("conflict"));
    const internal = toDisplayError(createAppError("internal"));
    const sources = [
      { error: null, setError: vi.fn() },
      { error: conflict, setError: vi.fn() },
      { error: internal, setError: vi.fn() },
    ];
    const { error, dismiss } = firstError(...sources);
    expect(error).toBe(conflict);
    dismiss();
    for (const source of sources) expect(source.setError).toHaveBeenCalledWith(null);
  });
});
