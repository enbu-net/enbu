import { describe, expect, it, vi } from "vite-plus/test";
import { createStore, listenWhileWatched } from "./store";

describe("createStore", () => {
  it("starts with the first subscriber and stops after the last", () => {
    const start = vi.fn();
    const stop = vi.fn();
    const store = createStore({ count: 0 }, { start, stop });
    const first = store.subscribe(() => {});
    const second = store.subscribe(() => {});
    expect(start).toHaveBeenCalledTimes(1);
    first();
    first();
    expect(stop).not.toHaveBeenCalled();
    second();
    expect(stop).toHaveBeenCalledTimes(1);
    expect(store.watched()).toBe(false);
  });

  it("tells subscribers of each change and keeps a reset quiet", () => {
    const store = createStore({ count: 0, label: "a" });
    const listener = vi.fn();
    store.subscribe(listener);
    store.set({ count: 1 });
    expect(store.get()).toEqual({ count: 1, label: "a" });
    store.reset({ count: 0, label: "b" });
    expect(listener).toHaveBeenCalledTimes(1);
    expect(store.get().label).toBe("b");
  });
});

describe("listenWhileWatched", () => {
  it("listens only while the store is watched", () => {
    const heard = vi.fn();
    const store = createStore({}, listenWhileWatched(window, "focus", heard));
    window.dispatchEvent(new Event("focus"));
    const leave = store.subscribe(() => {});
    window.dispatchEvent(new Event("focus"));
    leave();
    window.dispatchEvent(new Event("focus"));
    expect(heard).toHaveBeenCalledTimes(1);
  });
});
