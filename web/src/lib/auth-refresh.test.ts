import { describe, expect, it, vi } from "vite-plus/test";
import { createAuthRefresher, createAuthStore } from "./auth-refresh";

function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((res) => {
    resolve = res;
  });
  return { promise, resolve };
}

describe("createAuthRefresher", () => {
  it("shares an in-flight refresh across repeated calls", async () => {
    const pending = deferred<{ authenticated: boolean; workspace_configured: boolean }>();
    const fetchStatus = vi.fn(() => pending.promise);
    const setStatus = vi.fn();
    const refresher = createAuthRefresher({
      fetchStatus,
      setStatus,
      setError: vi.fn(),
      now: () => 1000,
    });

    const first = refresher.refresh({ force: true });
    const second = refresher.refresh({ force: true });

    expect(fetchStatus).toHaveBeenCalledTimes(1);
    pending.resolve({ authenticated: true, workspace_configured: false });
    await Promise.all([first, second]);
    expect(setStatus).toHaveBeenCalledWith({ authenticated: true, workspace_configured: false });
  });

  it("throttles non-forced refreshes within the minimum interval", async () => {
    let now = 1000;
    const fetchStatus = vi.fn(async () => ({ authenticated: true, workspace_configured: false }));
    const setStatus = vi.fn();
    const refresher = createAuthRefresher({
      fetchStatus,
      setStatus,
      setError: vi.fn(),
      now: () => now,
    });

    await refresher.refresh();
    now += 1000;
    await refresher.refresh();
    now += 4000;
    await refresher.refresh();

    expect(fetchStatus).toHaveBeenCalledTimes(2);
  });

  it("lets forced refreshes bypass the throttle", async () => {
    const fetchStatus = vi.fn(async () => ({ authenticated: true, workspace_configured: false }));
    const refresher = createAuthRefresher({
      fetchStatus,
      setStatus: vi.fn(),
      setError: vi.fn(),
      now: () => 1000,
    });

    await refresher.refresh({ force: true });
    await refresher.refresh({ force: true });

    expect(fetchStatus).toHaveBeenCalledTimes(2);
  });

  it("fetches again after a running request when the state it depends on changed", async () => {
    const stale = deferred<{ authenticated: boolean; workspace_configured: boolean }>();
    const fetchStatus = vi
      .fn()
      .mockImplementationOnce(() => stale.promise)
      .mockResolvedValueOnce({ authenticated: false, workspace_configured: true });
    const setStatus = vi.fn();
    const refresher = createAuthRefresher({
      fetchStatus,
      setStatus,
      setError: vi.fn(),
      now: () => 1000,
    });

    const running = refresher.refresh({ force: true });
    const first = refresher.refresh({ force: true, invalidate: true });
    const second = refresher.refresh({ force: true, invalidate: true });
    expect(fetchStatus).toHaveBeenCalledTimes(1);

    stale.resolve({ authenticated: false, workspace_configured: false });
    await Promise.all([running, first, second]);

    expect(fetchStatus).toHaveBeenCalledTimes(2);
    expect(setStatus).toHaveBeenCalledExactlyOnceWith({
      authenticated: false,
      workspace_configured: true,
    });
  });

  it("does not publish a failure from an invalidated request", async () => {
    const fetchStatus = vi
      .fn()
      .mockRejectedValueOnce({ code: "keyring_locked", message: "locked", params: {} })
      .mockResolvedValueOnce({ authenticated: true, workspace_configured: false });
    const setError = vi.fn();
    const refresher = createAuthRefresher({ fetchStatus, setStatus: vi.fn(), setError });

    const running = refresher.refresh();
    const current = refresher.refresh({ invalidate: true });
    await Promise.all([running, current]);

    expect(setError).toHaveBeenCalledExactlyOnceWith(null);
  });

  it("keeps the last status and reports why a read failed, until one succeeds", async () => {
    const fetchStatus = vi
      .fn()
      .mockRejectedValueOnce({ code: "keyring_locked", message: "locked", params: {} })
      .mockResolvedValueOnce({ authenticated: true, workspace_configured: true });
    const setStatus = vi.fn();
    const setError = vi.fn();
    const refresher = createAuthRefresher({ fetchStatus, setStatus, setError, now: () => 1000 });

    await refresher.refresh({ force: true });
    expect(setStatus).not.toHaveBeenCalled();
    expect(setError).toHaveBeenLastCalledWith(expect.objectContaining({ code: "keyring_locked" }));

    await refresher.refresh({ force: true });
    expect(setStatus).toHaveBeenLastCalledWith({ authenticated: true, workspace_configured: true });
    expect(setError).toHaveBeenLastCalledWith(null);
  });
});

describe("createAuthStore", () => {
  it("reads the status for its first subscriber and keeps it as the snapshot", async () => {
    const fetchStatus = vi.fn(async () => ({ authenticated: true, workspace_configured: false }));
    const store = createAuthStore(fetchStatus);
    const listener = vi.fn();
    store.subscribe(listener)();
    store.subscribe(listener);
    await vi.waitFor(() => expect(store.getSnapshot().status?.authenticated).toBe(true));
    expect(fetchStatus).toHaveBeenCalledTimes(1);
    expect(listener).toHaveBeenCalled();

    store.forget();
    expect(store.getSnapshot().status).toBeUndefined();
  });

  it("forgets why the previous repository's read failed", async () => {
    const fetchStatus = vi
      .fn()
      .mockRejectedValue({ code: "keyring_locked", message: "locked", params: {} });
    const store = createAuthStore(fetchStatus);
    store.subscribe(() => {});
    await vi.waitFor(() => expect(store.getSnapshot().error?.code).toBe("keyring_locked"));

    store.forget();
    expect(store.getSnapshot()).toEqual({ status: undefined, error: null });
  });

  it("reads again when the window regains focus, only while subscribed", async () => {
    const fetchStatus = vi.fn(async () => ({ authenticated: true, workspace_configured: false }));
    const store = createAuthStore(fetchStatus, { minIntervalMs: 0 });
    const leave = store.subscribe(() => {});
    await vi.waitFor(() => expect(store.getSnapshot().status).toBeDefined());
    window.dispatchEvent(new Event("focus"));
    await vi.waitFor(() => expect(fetchStatus).toHaveBeenCalledTimes(2));
    leave();
    window.dispatchEvent(new Event("focus"));
    expect(fetchStatus).toHaveBeenCalledTimes(2);
  });
});
