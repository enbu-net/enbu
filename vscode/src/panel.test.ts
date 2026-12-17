import type { ExtensionContext, OutputChannel } from "vscode";
import { afterEach, beforeEach, describe, expect, it, vi } from "vite-plus/test";
import { EnbuPanel } from "./panel";
import { RpcError } from "./rpc";

const host = vi.hoisted(() => {
  const workspace = {
    workspaceFolders: undefined as { uri: { scheme: string; fsPath: string } }[] | undefined,
    getConfiguration: () => ({ get: () => "" }),
    fs: { readFile: vi.fn(async () => Buffer.from("<head></head><body></body>")) },
  };
  function makePanel() {
    let onDispose: (() => void) | undefined;
    return {
      dispose: vi.fn(() => onDispose?.()),
      onDidDispose: (listener: () => void) => {
        onDispose = listener;
      },
      webview: {
        html: "",
        onDidReceiveMessage: vi.fn(),
        asWebviewUri: (uri: string) => uri,
        cspSource: "'self'",
      },
    };
  }
  const panels: ReturnType<typeof makePanel>[] = [];
  const createWebviewPanel = vi.fn(() => {
    const panel = makePanel();
    panels.push(panel);
    return panel;
  });
  const showErrorMessage = vi.fn();
  const sidecar = {
    client: { request: vi.fn(async () => ({ path: "/workspace" })) },
    info: { app_version: "1.0", methods: ["GetRepoStatus"] },
    dispose: vi.fn(),
  };
  return { workspace, createWebviewPanel, panels, showErrorMessage, sidecar };
});

vi.mock("vscode", () => ({
  Uri: { joinPath: (...parts: string[]) => parts.join("/") },
  ViewColumn: { Active: 1 },
  workspace: host.workspace,
  window: { createWebviewPanel: host.createWebviewPanel, showErrorMessage: host.showErrorMessage },
}));

vi.mock("./sidecar", () => ({
  resolveBinary: () => "enbu",
  startSidecar: async () => host.sidecar,
}));

const context = {
  extensionUri: "/extension",
  extensionPath: "/extension",
} as unknown as ExtensionContext;
const output = { appendLine: vi.fn() } as unknown as OutputChannel;

describe("starting the enbu panel", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    host.panels.length = 0;
    host.workspace.workspaceFolders = [{ uri: { scheme: "file", fsPath: "/workspace" } }];
  });

  afterEach(() => {
    host.panels.at(-1)?.dispose();
  });

  it("does not show the previous repository when opening the workspace fails", async () => {
    host.sidecar.client.request.mockRejectedValueOnce(new RpcError(-32000, "conflict"));
    await EnbuPanel.show(context, output);

    const panel = host.panels[0];
    expect(host.sidecar.client.request).toHaveBeenCalledWith("SelectRepository", ["/workspace"]);
    expect(host.showErrorMessage).toHaveBeenCalledOnce();
    expect(host.sidecar.dispose).toHaveBeenCalledOnce();
    expect(panel?.dispose).toHaveBeenCalledOnce();
    expect(panel?.webview.html).toBe("");
    expect(panel?.webview.onDidReceiveMessage).not.toHaveBeenCalled();
    expect(host.workspace.fs.readFile).not.toHaveBeenCalled();

    // An error from the requested folder must not leave a dead singleton.
    await EnbuPanel.show(context, output);
    expect(host.createWebviewPanel).toHaveBeenCalledTimes(2);
    expect(host.panels[1]?.webview.html).toContain("<body>");
  });

  it("does not report a failed startup selection after the panel was closed", async () => {
    host.sidecar.client.request.mockImplementationOnce(async () => {
      host.panels[0]?.dispose();
      throw new RpcError(-32000, "enbu exited");
    });
    await EnbuPanel.show(context, output);

    expect(host.showErrorMessage).not.toHaveBeenCalled();
    expect(host.workspace.fs.readFile).not.toHaveBeenCalled();
  });

  it("opens the chosen workspace when selection succeeds", async () => {
    await EnbuPanel.show(context, output);

    expect(host.sidecar.client.request).toHaveBeenCalledWith("SelectRepository", ["/workspace"]);
    expect(host.showErrorMessage).not.toHaveBeenCalled();
    expect(host.panels[0]?.webview.html).toContain("<body>");
  });

  it("opens normally without a workspace folder to select", async () => {
    host.workspace.workspaceFolders = undefined;
    await EnbuPanel.show(context, output);

    expect(host.sidecar.client.request).not.toHaveBeenCalled();
    expect(host.showErrorMessage).not.toHaveBeenCalled();
    expect(host.panels[0]?.webview.html).toContain("<body>");
  });
});
