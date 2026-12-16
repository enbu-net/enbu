import { describe, expect, it, vi } from "vite-plus/test";
import { parseHostMessage, VsCodeBridge, type HostMessage, type WebviewMessage } from "./vscode";

/** A bridge whose extension host is the test: it sees what the webview posts and answers. */
function setup() {
  const posted: WebviewMessage[] = [];
  const target = new EventTarget();
  const bridge = new VsCodeBridge({ postMessage: (message) => posted.push(message) }, target);
  const reply = (message: HostMessage) =>
    target.dispatchEvent(new MessageEvent("message", { data: message }));
  return { bridge, posted, reply, target };
}

describe("VsCodeBridge", () => {
  it("posts calls with fresh ids and resolves each with its own result", async () => {
    const { bridge, posted, reply } = setup();
    const first = bridge.call("GetArtifacts", ["/repo", "selection"]);
    const second = bridge.call("GetAppVersion", []);
    expect(posted).toEqual([
      { type: "call", id: 1, method: "GetArtifacts", params: ["/repo", "selection"] },
      { type: "call", id: 2, method: "GetAppVersion", params: [] },
    ]);

    reply({ type: "result", id: 2, result: "1.2.3" });
    reply({ type: "result", id: 1, result: { files: [], recovery: [], pending: 0, outbox: 0 } });
    await expect(second).resolves.toBe("1.2.3");
    await expect(first).resolves.toEqual({ files: [], recovery: [], pending: 0, outbox: 0 });
  });

  it("settles oversized draft requests locally without claiming retention or using an id", async () => {
    const { bridge, posted, reply } = setup();
    const limit = "k".repeat(16384);
    const tooLong = limit + "x";
    await expect(bridge.dotenvDraft(tooLong)).resolves.toBe("");
    await expect(bridge.dotenvDraft(tooLong, "draft")).resolves.toBe(false);
    await expect(bridge.dotenvDraft(tooLong, "")).resolves.toBe(true);
    await expect(bridge.dotenvDraft(limit, "x".repeat(2 * 1024 * 1024 + 1))).resolves.toBe(false);
    expect(posted).toHaveLength(0);
    const read = bridge.dotenvDraft(limit);
    expect(posted).toEqual([{ type: "dotenvDraft", id: 1, key: limit }]);
    reply({ type: "result", id: 1, result: "saved" });
    await expect(read).resolves.toBe("saved");
  });

  it("rejects with the AppError payload as the cause", async () => {
    const { bridge, reply } = setup();
    const call = bridge.call("AdmitArtifact", ["/repo", "selection", "request", "device"]);
    reply({ type: "error", id: 1, error: { code: "access_denied", message: "raw", params: {} } });
    const err = await call.catch((e: unknown) => e);
    expect((err as Error).cause).toMatchObject({ code: "access_denied" });
  });

  it("ignores messages that are not for a pending call", async () => {
    const { bridge, reply, target } = setup();
    const call = bridge.call("GetAppVersion", []);
    reply({ type: "result", id: 99, result: "stray" });
    target.dispatchEvent(new MessageEvent("message", { data: "not an object" }));
    reply({ type: "result", id: 1, result: "1.2.3" });
    await expect(call).resolves.toBe("1.2.3");
  });

  it("delivers events to the listeners of that name until they unsubscribe", () => {
    const { bridge, reply } = setup();
    const progress = vi.fn();
    const other = vi.fn();
    const off = bridge.on("test:progress", progress);
    bridge.on("test:other", other);

    reply({ type: "event", name: "test:progress", data: { op: "add" } });
    off();
    reply({ type: "event", name: "test:progress", data: { op: "push" } });

    expect(progress).toHaveBeenCalledOnce();
    expect(progress).toHaveBeenCalledWith({ op: "add" });
    expect(other).not.toHaveBeenCalled();
  });

  it("asks the extension host to open links", () => {
    const { bridge, posted } = setup();
    bridge.openExternal("https://github.com/enbu-net/enbu");
    expect(posted).toEqual([{ type: "openExternal", url: "https://github.com/enbu-net/enbu" }]);
  });
});

describe("parseHostMessage", () => {
  it("keeps well-formed messages and drops the rest", () => {
    expect(parseHostMessage({ type: "result", id: 1, result: 2 })).toEqual({
      type: "result",
      id: 1,
      result: 2,
    });
    expect(parseHostMessage({ type: "event", name: "n", data: 1 })).toEqual({
      type: "event",
      name: "n",
      data: 1,
    });
    expect(parseHostMessage({ type: "error", id: 1, error: { code: "conflict" } })).toMatchObject({
      type: "error",
      error: { code: "conflict" },
    });
    expect(parseHostMessage({ type: "error", id: 1, error: "boom" })).toBeUndefined();
    expect(parseHostMessage({ type: "result", id: "1" })).toBeUndefined();
    expect(parseHostMessage({ type: "event", name: 1 })).toBeUndefined();
    expect(parseHostMessage({ type: "other", id: 1 })).toBeUndefined();
    expect(parseHostMessage(null)).toBeUndefined();
  });
});
