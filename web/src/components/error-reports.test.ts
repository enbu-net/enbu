import { describe, expect, it, vi } from "vite-plus/test";
import { createErrorReports } from "./error-reports";

describe("createErrorReports", () => {
  it("catches the window's uncaught failures only while subscribed", () => {
    const reports = createErrorReports(window);
    const listener = vi.fn();
    const leave = reports.subscribe(listener);
    window.dispatchEvent(new ErrorEvent("error", { error: new Error("boom") }));
    expect(reports.getSnapshot()?.code).toBe("internal");
    expect(listener).toHaveBeenCalledTimes(1);

    reports.dismiss();
    expect(reports.getSnapshot()).toBeNull();
    leave();
    window.dispatchEvent(new ErrorEvent("error", { error: new Error("later") }));
    expect(reports.getSnapshot()).toBeNull();
  });

  it("shows what a render boundary reports", () => {
    const reports = createErrorReports(window);
    reports.report({ code: "keyring_locked", message: "locked", params: {} });
    expect(reports.getSnapshot()?.code).toBe("keyring_locked");
  });
});
