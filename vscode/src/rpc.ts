import type { Readable, Writable } from "node:stream";
import { createInterface } from "node:readline";
import { isRecord } from "../../web/src/lib/guards";
import type { AppErrorPayload } from "./protocol";

/**
 * A JSON-RPC 2.0 client for `enbu rpc --stdio`, one JSON message per line.
 * See desktop/rpc for the server side.
 *
 * Params and results carry secret values. Nothing here logs them.
 */

/** A failed call. data is the AppError payload when the method itself failed. */
export class RpcError extends Error {
  readonly code: number;
  readonly data: AppErrorPayload | undefined;

  constructor(code: number, message: string, data?: AppErrorPayload) {
    super(message);
    this.name = "RpcError";
    this.code = code;
    this.data = data;
  }
}

/** What the server asks of the client. */
export interface ClientHandlers {
  /** Shows a folder dialog; resolves to "" when the user cancels. */
  pickDirectory(): Promise<string>;
  openExternal(url: string): Promise<void>;
  event(name: string, data: unknown): void;
}

export interface InitializeResult {
  protocol_version: number;
  app_version: string;
  methods: string[];
  events: string[];
}

interface Message {
  jsonrpc?: string | undefined;
  id?: string | number | null | undefined;
  method?: string | undefined;
  params?: unknown;
  result?: unknown;
  error?: { code: number; message: string; data?: unknown } | undefined;
}

type Pending = { resolve: (value: unknown) => void; reject: (reason: unknown) => void };

const codeMethodNotFound = -32601;
const codeApplication = -32000;
const codeInvalidRequest = -32600;
// Matches desktop/rpc.maxMessageSize, including the terminating newline.
const maxMessageSize = 16 << 20;

export class RpcClient {
  readonly #output: Writable;
  readonly #handlers: ClientHandlers;
  readonly #pending = new Map<number, Pending>();
  #nextID = 0;
  #closed = false;

  constructor(input: Readable, output: Writable, handlers: ClientHandlers) {
    this.#output = output;
    this.#handlers = handlers;
    const lines = createInterface({ input, crlfDelay: Infinity });
    lines.on("line", (line) => this.#receive(line));
    lines.on("close", () => this.dispose());
    lines.on("error", () => this.dispose());
    output.on("error", () => this.dispose());
  }

  /** Calls a server method with positional params. */
  request(method: string, params: unknown[] = []): Promise<unknown> {
    if (this.#closed) return Promise.reject(new RpcError(codeApplication, "enbu is not running"));
    const id = ++this.#nextID;
    return new Promise((resolve, reject) => {
      const line = `${JSON.stringify({ jsonrpc: "2.0", id, method, params })}\n`;
      if (Buffer.byteLength(line) > maxMessageSize) {
        reject(
          new RpcError(codeInvalidRequest, "message too large", {
            code: "invalid_argument",
            message: "message too large",
            params: {},
          }),
        );
        return;
      }
      this.#pending.set(id, { resolve, reject });
      this.#output.write(line);
    });
  }

  /** Rejects the calls in flight; later calls fail at once. */
  dispose(): void {
    this.#fail(new RpcError(codeApplication, "enbu exited"));
  }

  #fail(error: RpcError): void {
    if (this.#closed) return;
    this.#closed = true;
    for (const pending of this.#pending.values()) {
      pending.reject(error);
    }
    this.#pending.clear();
  }

  #send(message: Message): void {
    if (this.#closed) return;
    this.#output.write(`${JSON.stringify(message)}\n`);
  }

  #receive(line: string): void {
    if (this.#closed || line.trim() === "") return;
    let parsed: unknown;
    try {
      parsed = JSON.parse(line);
    } catch {
      return;
    }
    const message = parseMessage(parsed);
    if (!message) return;
    if (typeof message.method === "string") {
      this.#serve(message.id, message.method, message.params);
      return;
    }
    if (message.jsonrpc === "2.0" && message.id === null && message.error) {
      // No request ID means we cannot know which result will never arrive.
      this.#fail(new RpcError(message.error.code, "enbu protocol error"));
      this.#output.end();
      return;
    }
    if (typeof message.id !== "number") return;
    const pending = this.#pending.get(message.id);
    if (!pending) return;
    this.#pending.delete(message.id);
    if (message.error) {
      const { code, message: text, data } = message.error;
      pending.reject(new RpcError(code, text, appErrorPayload(data)));
    } else {
      pending.resolve(message.result ?? null);
    }
  }

  /** Answers a request or notification from the server. */
  #serve(id: Message["id"], method: string, params: unknown): void {
    const args = Array.isArray(params) ? params : [];
    let work: Promise<unknown>;
    switch (method) {
      case "event": {
        if (isRecord(params) && typeof params.name === "string") {
          this.#handlers.event(params.name, params.data);
        }
        return;
      }
      case "pickDirectory":
        work = this.#handlers.pickDirectory();
        break;
      case "openExternal":
        work =
          typeof args[0] === "string"
            ? this.#handlers.openExternal(args[0])
            : Promise.reject(new Error("url required"));
        break;
      default:
        if (id !== undefined && id !== null) {
          this.#send({
            jsonrpc: "2.0",
            id,
            error: { code: codeMethodNotFound, message: "method not found" },
          });
        }
        return;
    }
    if (id === undefined || id === null) return;
    work.then(
      (result) => this.#send({ jsonrpc: "2.0", id, result: result ?? null }),
      () =>
        this.#send({
          jsonrpc: "2.0",
          id,
          error: { code: codeApplication, message: `${method} failed` },
        }),
    );
  }
}

/** Reads one JSON-RPC message; a message of another shape is dropped. */
function parseMessage(value: unknown): Message | undefined {
  if (!isRecord(value)) return undefined;
  const { jsonrpc, id, method, params, result, error } = value;
  if (jsonrpc !== undefined && typeof jsonrpc !== "string") return undefined;
  if (id !== undefined && id !== null && typeof id !== "string" && typeof id !== "number") {
    return undefined;
  }
  if (method !== undefined && typeof method !== "string") return undefined;
  let rpcError: Message["error"];
  if (error !== undefined && error !== null) {
    if (!isRecord(error) || typeof error.code !== "number") return undefined;
    const text = typeof error.message === "string" ? error.message : "";
    rpcError = { code: error.code, message: text, data: error.data };
  }
  return { jsonrpc, id, method, params, result, error: rpcError };
}

function appErrorPayload(data: unknown): AppErrorPayload | undefined {
  if (!isRecord(data) || typeof data.code !== "string" || data.code === "") return undefined;
  const message = typeof data.message === "string" ? data.message : undefined;
  const params = isRecord(data.params)
    ? Object.fromEntries(
        Object.entries(data.params).filter(
          (entry): entry is [string, string] => typeof entry[1] === "string",
        ),
      )
    : undefined;
  return { code: data.code, message, params };
}

function strings(list: unknown): string[] {
  return Array.isArray(list) ? list.filter((item): item is string => typeof item === "string") : [];
}

function initializeResult(value: unknown): InitializeResult | undefined {
  if (!isRecord(value)) return undefined;
  const { protocol_version, app_version, methods, events } = value;
  if (typeof protocol_version !== "number" || typeof app_version !== "string") return undefined;
  return { protocol_version, app_version, methods: strings(methods), events: strings(events) };
}

/** Sends the handshake and checks that the server speaks this protocol. */
export async function initialize(client: RpcClient): Promise<InitializeResult> {
  const answer = await client.request("initialize");
  const version = isRecord(answer) ? answer.protocol_version : undefined;
  if (version !== protocolVersion) {
    throw new RpcError(codeApplication, `unsupported enbu protocol version ${String(version)}`);
  }
  const result = initializeResult(answer);
  if (!result) throw new RpcError(codeApplication, "invalid enbu initialize result");
  return result;
}

/** The protocol version of desktop/rpc this extension speaks. */
export const protocolVersion = 3;
