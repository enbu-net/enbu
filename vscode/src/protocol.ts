import type {
  AppErrorPayload,
  HostMessage,
  WebviewMessage,
} from "../../web/src/lib/webview-protocol";

import { isRecord } from "../../web/src/lib/guards";

// The messages are defined once, beside the webview side in web/src/lib.
export type { AppErrorPayload, HostMessage, WebviewMessage };

/**
 * Checks a message from the webview. Calls must name a method enbu serves, and
 * links must be http or https. Anything else is dropped.
 */
export function parseWebviewMessage(
  data: unknown,
  methods: ReadonlySet<string>,
): WebviewMessage | undefined {
  if (!isRecord(data)) return undefined;
  const message = data;
  switch (message.type) {
    case "call": {
      const { id, method, params } = message;
      if (typeof id !== "number" || !Number.isSafeInteger(id)) return undefined;
      if (typeof method !== "string" || !methods.has(method)) return undefined;
      if (!Array.isArray(params)) return undefined;
      const args: unknown[] = params;
      return { type: "call", id, method, params: args };
    }
    case "openExternal": {
      const { url } = message;
      if (typeof url !== "string" || !isWebURL(url)) return undefined;
      return { type: "openExternal", url };
    }
    default:
      return undefined;
  }
}

export function isWebURL(url: string): boolean {
  try {
    const { protocol } = new URL(url);
    return protocol === "https:" || protocol === "http:";
  } catch {
    return false;
  }
}

/** The payload the UI shows for a failure that carries no AppError. */
export const internalError: AppErrorPayload = {
  code: "internal",
  message: "internal error",
  params: {},
};
