import { asPayload } from "./app-error";
import { isRecord } from "./guards";
import type { HostMessage, WebviewMessage } from "./webview-protocol";

export type { HostMessage, WebviewMessage } from "./webview-protocol";

/**
 * The UI inside a VS Code webview. The extension host relays each call to
 * `enbu rpc --stdio`, which serves the desktop app's Go service, and relays its
 * events back. The webview never talks to enbu itself. The messages are in
 * webview-protocol.ts.
 */
/** Reads a message from the extension host; anything else is ignored. */
export function parseHostMessage(data: unknown): HostMessage | undefined {
  if (!isRecord(data)) return undefined;
  if (data.type === "event") {
    return typeof data.name === "string"
      ? { type: "event", name: data.name, data: data.data }
      : undefined;
  }
  if (typeof data.id !== "number") return undefined;
  if (data.type === "result") return { type: "result", id: data.id, result: data.result };
  const error = data.type === "error" ? asPayload(data.error) : undefined;
  return error ? { type: "error", id: data.id, error } : undefined;
}

export interface VsCodeApi {
  postMessage(message: WebviewMessage): void;
}

declare function acquireVsCodeApi(): VsCodeApi;

/** Whether the UI runs in a VS Code webview. */
export const inVsCode = typeof acquireVsCodeApi === "function";

type Pending = { resolve: (value: unknown) => void; reject: (reason: unknown) => void };

export class VsCodeBridge {
  readonly #api: VsCodeApi;
  readonly #pending = new Map<number, Pending>();
  readonly #listeners = new Map<string, Set<(data: unknown) => void>>();
  #nextID = 0;

  constructor(api: VsCodeApi, target: Pick<Window, "addEventListener">) {
    this.#api = api;
    target.addEventListener("message", (event) => this.#receive(event.data));
  }

  /** Calls a desktop service method. A failure rejects with the AppError payload as its cause. */
  call(method: string, params: unknown[]): Promise<unknown> {
    return this.#request((id) => ({ type: "call", id, method, params }));
  }

  dotenvDraft(owner: string, key: string, value?: string): Promise<unknown> {
    // The extension drops oversized messages without a reply. A key it can
    // never retain is always empty, and there is nothing to clear.
    if (key.length > 16384) return Promise.resolve(value === undefined ? "" : value === "");
    if (value !== undefined && value.length > 2 * 1024 * 1024) {
      // Invalidate the older acknowledged version without sending the large
      // snapshot. Only report the new draft unavailable after the reply.
      return this.dotenvDraft(owner, key, "").then(() => false);
    }
    return this.#request((id) =>
      value === undefined
        ? { type: "dotenvDraft", id, owner, key }
        : { type: "dotenvDraft", id, owner, key, value },
    );
  }

  #request(message: (id: number) => WebviewMessage): Promise<unknown> {
    const id = ++this.#nextID;
    return new Promise((resolve, reject) => {
      this.#pending.set(id, { resolve, reject });
      this.#api.postMessage(message(id));
    });
  }

  /** Subscribes to a backend event; returns the unsubscribe function. */
  on(name: string, listener: (data: unknown) => void): () => void {
    let listeners = this.#listeners.get(name);
    if (!listeners) {
      listeners = new Set();
      this.#listeners.set(name, listeners);
    }
    listeners.add(listener);
    return () => listeners.delete(listener);
  }

  openExternal(url: string): void {
    this.#api.postMessage({ type: "openExternal", url });
  }

  #receive(data: unknown): void {
    const message = parseHostMessage(data);
    if (!message) return;
    switch (message.type) {
      case "result":
      case "error": {
        const pending = this.#pending.get(message.id);
        if (!pending) return;
        this.#pending.delete(message.id);
        if (message.type === "result") {
          pending.resolve(message.result);
        } else {
          pending.reject(new Error("enbu call failed", { cause: message.error }));
        }
        return;
      }
      case "event":
        for (const listener of this.#listeners.get(message.name) ?? []) listener(message.data);
        return;
    }
  }
}

export const vscodeBridge: VsCodeBridge | undefined = inVsCode
  ? new VsCodeBridge(acquireVsCodeApi(), window)
  : undefined;
