import { describe, expect, it, vi } from "vite-plus/test";
import { OAuthState, type OAuthStart, type OAuthStatus } from "../../lib/types";
import { createLoginFlow, secondsLeft, type LoginFlowDeps } from "./login-flow";

describe("secondsLeft", () => {
  it("rounds up to whole seconds and stops at 0", () => {
    const expires = "2026-01-01T00:00:10.000Z";
    const at = (iso: string) => new Date(iso).getTime();
    expect(secondsLeft(expires, at("2026-01-01T00:00:00.000Z"))).toBe(10);
    expect(secondsLeft(expires, at("2026-01-01T00:00:09.001Z"))).toBe(1);
    expect(secondsLeft(expires, at("2026-01-01T00:00:11.000Z"))).toBe(0);
  });
});

const started = (id: string): OAuthStart => ({
  session_id: id,
  expires_at: "2026-01-01T00:00:10.000Z",
  user_code: "CODE",
  verification_uri: "https://github.com/login/device",
});
const answer = (state: OAuthState): OAuthStatus => ({ state, error: null });

/** A flow whose clock and timer the test drives: tick() runs one poll. */
function setup(overrides: Partial<LoginFlowDeps> = {}) {
  const timer: { tick: (() => void) | null } = { tick: null };
  const loginStatus = vi.fn<(id: string) => Promise<OAuthStatus>>(async () =>
    answer(OAuthState.OAuthPending),
  );
  const deps = {
    startLogin: vi.fn(async () => started("one")),
    loginStatus,
    cancelLogin: vi.fn(async () => {}),
    onSuccess: vi.fn(async () => {}),
    now: () => 0,
    every: (tick: () => void) => {
      timer.tick = tick;
      return () => {
        timer.tick = null;
      };
    },
    ...overrides,
  };
  const flow = createLoginFlow(deps);
  const tick = async () => {
    timer.tick?.();
    await vi.waitFor(() => expect(loginStatus).toHaveBeenCalled());
  };
  return { flow, deps, loginStatus, timer, tick };
}

describe("createLoginFlow", () => {
  it("polls while watched and calls onSuccess once the sign-in completes", async () => {
    const { flow, deps, loginStatus, timer, tick } = setup();
    flow.subscribe(() => {});
    await flow.begin();
    expect(flow.getSnapshot().start?.session_id).toBe("one");
    expect(timer.tick).not.toBeNull();

    loginStatus.mockResolvedValueOnce(answer(OAuthState.OAuthSuccess));
    await tick();
    await vi.waitFor(() => expect(deps.onSuccess).toHaveBeenCalledTimes(1));
    expect(flow.getSnapshot().start).toBeNull();
    expect(timer.tick).toBeNull();
  });

  it("calls the onSuccess that begin was given, not the first one", async () => {
    const { flow, loginStatus, deps, tick } = setup();
    const latest = vi.fn(async () => {});
    flow.subscribe(() => {});
    await flow.begin(latest);
    loginStatus.mockResolvedValueOnce(answer(OAuthState.OAuthSuccess));
    await tick();
    await vi.waitFor(() => expect(latest).toHaveBeenCalledTimes(1));
    expect(deps.onSuccess).not.toHaveBeenCalled();
  });

  it("shows a failing onSuccess as the screen's error", async () => {
    const { flow, loginStatus, tick } = setup({
      onSuccess: vi.fn().mockRejectedValue(new Error("reload failed")),
    });
    flow.subscribe(() => {});
    await flow.begin();
    loginStatus.mockResolvedValueOnce(answer(OAuthState.OAuthSuccess));
    await tick();
    await vi.waitFor(() => expect(flow.getSnapshot().error?.code).toBe("internal"));
    expect(flow.getSnapshot()).toMatchObject({ start: null, status: null });
  });

  it("cancels the sign-in and stops polling when the last subscriber leaves", async () => {
    const { flow, deps, timer } = setup();
    const leave = flow.subscribe(() => {});
    await flow.begin();
    leave();
    expect(deps.cancelLogin).toHaveBeenCalledWith("one");
    expect(timer.tick).toBeNull();
    expect(flow.getSnapshot().start).toBeNull();
  });

  it("auto-starts once when a subscriber leaves and comes back, as StrictMode does", async () => {
    const { flow, deps } = setup({
      startLogin: vi
        .fn()
        .mockResolvedValueOnce(started("stale"))
        .mockResolvedValueOnce(started("kept")),
      autoStart: true,
    });
    flow.subscribe(() => {})();
    flow.subscribe(() => {});
    await vi.waitFor(() => expect(flow.getSnapshot().start?.session_id).toBe("kept"));
    expect(deps.cancelLogin).toHaveBeenCalledWith("stale");
    expect(deps.cancelLogin).not.toHaveBeenCalledWith("kept");
  });

  it("shows why the sign-in could not start", async () => {
    const { flow } = setup({ startLogin: vi.fn().mockRejectedValue(new Error("offline")) });
    flow.subscribe(() => {});
    await flow.begin();
    expect(flow.getSnapshot()).toMatchObject({ start: null, starting: false });
    expect(flow.getSnapshot().error?.code).toBe("internal");
    flow.clearError();
    expect(flow.getSnapshot().error).toBeNull();
  });

  it("reports a poll that failed and keeps the code on screen", async () => {
    const { flow, loginStatus, tick } = setup();
    flow.subscribe(() => {});
    await flow.begin();
    loginStatus.mockRejectedValueOnce(new Error("network"));
    await tick();
    await vi.waitFor(() => expect(flow.getSnapshot().status?.state).toBe(OAuthState.OAuthError));
    expect(flow.getSnapshot().start?.session_id).toBe("one");
  });
});
