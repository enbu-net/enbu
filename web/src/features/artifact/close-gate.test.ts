import { expect, it, vi } from "vite-plus/test";
import { createCloseGate } from "./close-gate";

it("releases a held gate when its screen goes away without an explicit close", async () => {
  const apply = vi.fn(async (_open: boolean) => {});
  const gate = createCloseGate(apply);
  const leave = gate.subscribe();
  await gate.set(true);
  leave();
  expect(apply.mock.calls).toEqual([[true], [false]]);
});

it("does not release twice after an explicit close, and keeps it while still shown", async () => {
  const apply = vi.fn(async (_open: boolean) => {});
  const gate = createCloseGate(apply);
  const leave = gate.subscribe();
  await gate.set(true);
  await gate.set(false);
  leave();
  expect(apply.mock.calls).toEqual([[true], [false]]);
  const again = gate.subscribe();
  await gate.set(true);
  expect(apply.mock.calls.at(-1)).toEqual([true]);
  again();
});

it("releases an acquire that answers after the screen went away", async () => {
  let answer = () => {};
  const apply = vi.fn(
    (open: boolean) =>
      new Promise<void>((resolve) => {
        if (open) answer = resolve;
        else resolve();
      }),
  );
  const gate = createCloseGate(apply);
  const leave = gate.subscribe();
  const acquiring = gate.set(true);
  leave();
  answer();
  await acquiring;
  expect(apply.mock.calls).toEqual([[true], [false]]);
});
