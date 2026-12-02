import { act } from "react";
import fc from "fast-check";
import { describe, expect, it } from "vite-plus/test";
import { createAppError, toDisplayError } from "./app-error";
import { nth } from "../test/must";
import { renderHook, settle, setupDom, unmount } from "../test/dom";
import { initialQuery, queryLoading, queryReducer, useQuery, type QueryEvent } from "./use-query";

setupDom();

/** A promise the test settles by hand. */
function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (err: unknown) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

const failure = toDisplayError(createAppError("conflict"));

describe("queryReducer", () => {
  it("is loading until an answer for the key arrives", () => {
    expect(queryLoading(initialQuery, null)).toBe(false);
    expect(queryLoading(initialQuery, "a")).toBe(true);
    const loaded = queryReducer(initialQuery, { type: "loaded", key: "a", data: 1 });
    expect(queryLoading(loaded, "a")).toBe(false);
    expect(queryLoading(loaded, "b")).toBe(true);
    expect(queryLoading(queryReducer(loaded, { type: "reloading" }), "a")).toBe(true);
  });

  it("keeps the data through a failure and clears the failure on the next answer", () => {
    const events = fc.oneof(
      fc.constant<QueryEvent<number>>({ type: "reloading" }),
      fc.integer().map<QueryEvent<number>>((data) => ({ type: "loaded", key: "k", data })),
      fc.constant<QueryEvent<number>>({ type: "failed", key: "k", error: failure }),
    );
    fc.assert(
      fc.property(fc.array(events), (list) => {
        const state = list.reduce(queryReducer<number>, initialQuery);
        const lastLoaded = list.findLast((event) => event.type === "loaded");
        const lastAnswer = list.findLast((event) => event.type !== "reloading");
        expect(state.data).toBe(lastLoaded?.type === "loaded" ? lastLoaded.data : undefined);
        expect(state.error).toBe(lastAnswer?.type === "failed" ? failure : null);
      }),
    );
  });
});

describe("useQuery", () => {
  it("loads for the key and again when it changes", async () => {
    const query = renderHook((key: string) => useQuery(key, async () => `data:${key}`), "a");
    expect(query().loading).toBe(true);
    await settle();
    expect(query()).toMatchObject({ data: "data:a", loading: false, error: null });
    query.rerender("b");
    expect(query()).toMatchObject({ data: "data:a", loading: true });
    await settle();
    expect(query().data).toBe("data:b");
  });

  it("reads nothing for a null key", async () => {
    let calls = 0;
    const query = renderHook(() => useQuery(null, async () => ++calls));
    await act(async () => query().reload());
    expect(calls).toBe(0);
    expect(query().loading).toBe(false);
  });

  it("lets only the newest read land, however the answers come back", async () => {
    await fc.assert(
      fc.asyncProperty(
        fc.integer({ min: 1, max: 5 }),
        fc.infiniteStream(fc.boolean()),
        async (reads, order) => {
          const pending: ReturnType<typeof deferred<number>>[] = [];
          const query = renderHook(() =>
            useQuery("k", () => {
              const next = deferred<number>();
              pending.push(next);
              return next.promise;
            }),
          );
          const reloads: Promise<void>[] = [];
          act(() => {
            for (let i = 1; i < reads; i++) reloads.push(query().reload());
          });
          // Settle the reads in an order the stream picks.
          const open = pending.map((read, index) => ({ read, index }));
          const picks = order[Symbol.iterator]();
          while (open.length > 0) {
            const at = picks.next().value === true ? 0 : open.length - 1;
            const { read, index } = nth(open.splice(at, 1), 0);
            await act(async () => read.resolve(index));
          }
          await act(async () => {
            await Promise.all(reloads);
          });
          expect(query()).toMatchObject({ data: pending.length - 1, loading: false });
          unmount();
        },
      ),
      { numRuns: 30 },
    );
  });

  it("keeps the last data and shows the failure until the next answer", async () => {
    let fail = false;
    const query = renderHook(() =>
      useQuery("k", async () => {
        if (fail) throw createAppError("conflict");
        return "ok";
      }),
    );
    await settle();
    fail = true;
    await act(async () => query().reload());
    expect(query()).toMatchObject({ data: "ok", loading: false });
    expect(query().error?.code).toBe("conflict");
    fail = false;
    await act(async () => query().reload());
    expect(query().error).toBeNull();
  });

  it("drops a read still running when an action sets the data", async () => {
    const slow = deferred<string>();
    const query = renderHook(() => useQuery("k", () => slow.promise));
    act(() => query().setData("from action"));
    await act(async () => slow.resolve("stale"));
    expect(query()).toMatchObject({ data: "from action", loading: false });
  });

  it("reads nothing once the component is gone", async () => {
    let calls = 0;
    const query = renderHook(() => useQuery("k", async () => ++calls));
    await settle();
    const { reload } = query();
    unmount();
    await reload();
    expect(calls).toBe(1);
  });
});
