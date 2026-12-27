import {
  Browser,
  Events,
  Clipboard,
  objectNames,
  setTransport,
  type RuntimeTransport,
} from "@wailsio/runtime";
import { isRecord } from "./guards";
import { host } from "./host";
import { vscodeBridge, type VsCodeBridge } from "./vscode";

/**
 * The runtime transport of a VS Code webview: the generated bindings' calls go
 * to the extension host by method name, and come back as the desktop app's do.
 * The webview has no other Wails runtime to call, nor a way to cancel a call.
 */
function vscodeTransport(bridge: VsCodeBridge): RuntimeTransport {
  return {
    async call(objectID, _method, _windowName, args) {
      if (objectID !== objectNames.Call) return undefined;
      const call: unknown = args;
      if (!isRecord(call) || typeof call.methodName !== "string") return undefined;
      const method = call.methodName.slice(call.methodName.lastIndexOf(".") + 1);
      const params: unknown[] = Array.isArray(call.args) ? call.args : [];
      return bridge.call(method, params);
    },
  };
}

if (host === "vscode" && vscodeBridge) setTransport(vscodeTransport(vscodeBridge));

export function openURL(url: string): void {
  if (host === "vscode") {
    vscodeBridge?.openExternal(url);
    return;
  }
  if (host === "preview") {
    window.open(url, "_blank", "noopener,noreferrer");
    return;
  }
  Browser.OpenURL(url).catch((err: unknown) => console.error("opening URL failed", err));
}

/**
 * Puts text on the clipboard. The desktop app goes through Wails, which also
 * works when the webview's own clipboard API is refused.
 */
export async function writeClipboard(text: string): Promise<void> {
  if (host === "desktop") await Clipboard.SetText(text);
  else await navigator.clipboard.writeText(text);
}

/** Reads the clipboard's text; rejects where the host does not allow it. */
export async function readClipboard(): Promise<string> {
  if (host === "desktop") return Clipboard.Text();
  return navigator.clipboard.readText();
}

let installed = false;

/**
 * A desktop or VS Code webview would open links with target=_blank, or
 * window.open, as a new window or not at all. Send them to the OS browser
 * instead.
 */
export function installExternalLinkHandling(): void {
  if (installed || host === "preview") return;
  installed = true;

  document.addEventListener("click", (event) => {
    const anchor =
      event.target instanceof Element ? event.target.closest("a[target='_blank']") : null;
    if (!(anchor instanceof HTMLAnchorElement)) return;
    event.preventDefault();
    openURL(anchor.href);
  });

  const originalOpen = window.open.bind(window);
  window.open = (url?: string | URL, target?: string, features?: string): WindowProxy | null => {
    const href = url?.toString() ?? "";
    if (!href) return originalOpen(url, target, features);
    openURL(href);
    return null;
  };
}

/** Exchange an in-memory VS Code draft; other hosts never accept draft text. */
export async function exchangeDotenvDraft(
  owner: string,
  key: string,
  draft?: string,
): Promise<unknown> {
  return vscodeBridge?.dotenvDraft(owner, key, draft);
}

/** Native close requests are vetoed until the desktop preference queue drains. */
export function onNativeDisplayClose(onClose: () => void): void {
  Events.On("enbu:display-close", onClose);
}

/** Start native preference calls once the document has completed navigation.
 * The initial app render must not depend on the host replying. */
export function pageLoaded(): Promise<void> {
  if (document.readyState === "complete") return Promise.resolve();
  return new Promise((resolve) => window.addEventListener("load", () => resolve(), { once: true }));
}
