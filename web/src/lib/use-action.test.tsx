import { describe, expect, it } from "vite-plus/test";
import { act } from "react-dom/test-utils";
import { createAppError } from "./app-error";
import { root, setupDom } from "../test/dom";
import { useAction } from "./use-action";

setupDom();

function harness() {
  const seen: { current: ReturnType<typeof useAction> | null } = { current: null };
  function Probe() {
    seen.current = useAction();
    return null;
  }
  act(() => root.render(<Probe />));
  return () => {
    if (!seen.current) throw new Error("not rendered");
    return seen.current;
  };
}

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
