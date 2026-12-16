import { expect, it, vi } from "vite-plus/test";
import { createCloseGroup } from "./close-gate";

it("releases a held gate when its screen goes away without an explicit close", async () => {
  const apply = vi.fn(async (_open: boolean) => {});
  const createGate = createCloseGroup(apply);
  const gate = createGate();
  const leave = gate.subscribe();
  await gate.set(true);
  leave();
  await createGate().set(false);
  expect(apply.mock.calls).toEqual([[true], [false]]);
});

it("does not release twice after an explicit close, and keeps it while still shown", async () => {
  const apply = vi.fn(async (_open: boolean) => {});
  const createGate = createCloseGroup(apply);
  const gate = createGate();
  const leave = gate.subscribe();
  await gate.set(true);
  await gate.set(false);
  leave();
  await createGate().set(false);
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
  const createGate = createCloseGroup(apply);
  const gate = createGate();
  const leave = gate.subscribe();
  const acquiring = gate.set(true);
  await Promise.resolve();
  leave();
  answer();
  await acquiring;
  await createGate().set(false);
  expect(apply.mock.calls).toEqual([[true], [false]]);
});

it("holds a single native flag until both overlapping editors leave", async () => {
  const apply = vi.fn(async (_open: boolean) => {});
  const createGate = createCloseGroup(apply);
  const first = createGate();
  const second = createGate();
  const leave = first.subscribe();
  const done = second.subscribe();
  await Promise.all([first.set(true), second.set(true)]);
  leave();
  await second.set(true);
  expect(apply.mock.calls).toEqual([[true]]);
  await second.set(false);
  done();
  expect(apply.mock.calls).toEqual([[true], [false]]);
});

it("allows a failed host transition to be retried without losing another lease", async () => {
  const apply = vi.fn(async (_open: boolean) => {});
  const createGate = createCloseGroup(apply);
  const first = createGate();
  const second = createGate();
  const leave = first.subscribe();
  const done = second.subscribe();
  apply.mockRejectedValueOnce(new Error("host unavailable"));
  await expect(first.set(true)).rejects.toThrow("host unavailable");
  await first.set(true);
  apply.mockRejectedValueOnce(new Error("host unavailable"));
  await expect(first.set(false)).rejects.toThrow("host unavailable");
  await second.set(true);
  leave();
  await second.set(false);
  done();
  expect(apply.mock.calls).toEqual([[true], [true], [false], [false]]);
});
