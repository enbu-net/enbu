import { describe, expect, it, vi } from "vite-plus/test";
import { createErrorReports } from "./error-reports";

describe("createErrorReports", () => {
  it("catches the window's uncaught failures only while subscribed", () => {
    // A stand-in window: an error event on the real one reaches the test runner too.
    const target = new EventTarget() as Window;
    const reports = createErrorReports(target);
    const listener = vi.fn();
    const leave = reports.subscribe(listener);
    target.dispatchEvent(new ErrorEvent("error", { error: new Error("boom") }));
    expect(reports.getSnapshot()?.code).toBe("internal");
    expect(listener).toHaveBeenCalledTimes(1);

    reports.dismiss();
    expect(reports.getSnapshot()).toBeNull();
    leave();
    target.dispatchEvent(new ErrorEvent("error", { error: new Error("later") }));
    expect(reports.getSnapshot()).toBeNull();
  });

  it("shows what a render boundary reports", () => {
    const reports = createErrorReports(window);
    reports.report({ code: "keyring_locked", message: "locked", params: {} });
    expect(reports.getSnapshot()?.code).toBe("keyring_locked");
  });
});
