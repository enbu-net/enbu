import { describe, expect, it, vi } from "vite-plus/test";

const runtime = vi.hoisted(() => ({
  OpenURL: vi.fn(async () => {}),
}));
vi.mock("@wailsio/runtime", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@wailsio/runtime")>()),
  Browser: { OpenURL: runtime.OpenURL },
}));

// Importing the real runtime starts a window.setInterval that polls for its
// environment. A tick after jsdom tears the window down throws an unhandled
// ReferenceError, so the runtime's timers are registered as fakes and dropped.
vi.useFakeTimers();
const { installExternalLinkHandling, openURL, pageLoaded } = await import("./platform");
// The import above is the module's setup; its timers are checked once, here.
// oxlint-disable-next-line vitest/no-standalone-expect -- see above
expect(vi.getTimerCount()).toBeGreaterThan(0);
vi.clearAllTimers();
vi.useRealTimers();

describe("platform", () => {
  it("opens links in the OS browser", () => {
    openURL("https://github.com/enbu-net/enbu");
    expect(runtime.OpenURL).toHaveBeenCalledWith("https://github.com/enbu-net/enbu");
  });

  it("sends new-window links and window.open to the OS browser", () => {
    installExternalLinkHandling();
    runtime.OpenURL.mockClear();

    const anchor = document.createElement("a");
    anchor.href = "https://example.com/docs";
    anchor.target = "_blank";
    const label = document.createElement("span");
    anchor.append(label);
    document.body.append(anchor);
    const click = new MouseEvent("click", { bubbles: true, cancelable: true });
    label.dispatchEvent(click);
    anchor.remove();

    expect(click.defaultPrevented).toBe(true);
    expect(runtime.OpenURL).toHaveBeenCalledWith("https://example.com/docs");
    expect(window.open("https://example.com/other")).toBeNull();
    expect(runtime.OpenURL).toHaveBeenLastCalledWith("https://example.com/other");
  });
});

it("waits for document navigation without blocking synchronous UI work", async () => {
  const readiness = vi.spyOn(document, "readyState", "get").mockReturnValue("interactive");
  const called = vi.fn();
  const ready = pageLoaded().then(called);
  await Promise.resolve();
  expect(called).not.toHaveBeenCalled();
  window.dispatchEvent(new Event("load"));
  await ready;
  expect(called).toHaveBeenCalledOnce();
  readiness.mockReturnValue("complete");
  await pageLoaded();
  readiness.mockRestore();
});
