import { m } from "../paraglide/messages";
import { getLocale, type Locale } from "../paraglide/runtime";
import { isRecord } from "./guards";
import type { AppErrorPayload } from "./webview-protocol";

type Messages = typeof m;

/** The codes the UI can show, one per error_* message. */
export type ErrorCode = {
  [K in keyof Messages]: K extends `error_${infer Code}` ? Code : never;
}[keyof Messages];

export type { AppErrorPayload } from "./webview-protocol";

declare const displayErrorBrand: unique symbol;

export type DisplayError = {
  readonly code: ErrorCode;
  readonly params: Readonly<Record<string, string>>;
  readonly [displayErrorBrand]: true;
};

const knownCodes = new Set<string>(
  Object.keys(m)
    .filter((key) => key.startsWith("error_"))
    .map((key) => key.slice("error_".length)),
);

export class AppError extends Error {
  readonly payload: AppErrorPayload;

  constructor(payload: AppErrorPayload) {
    super(payload.message ?? payload.code);
    this.name = "AppError";
    this.payload = {
      code: payload.code,
      message: payload.message,
      params: { ...payload.params },
    };
  }
}

export function createAppError(code: ErrorCode, params: Record<string, string> = {}): AppError {
  return new AppError({ code, params });
}

export function toDisplayError(error: unknown): DisplayError {
  const payload = error instanceof AppError ? error.payload : asPayload(error);
  if (!payload || !isErrorCode(payload.code)) {
    return makeDisplayError("internal");
  }
  return makeDisplayError(payload.code, payload.params);
}

export function displayError(code: ErrorCode, params: Record<string, string> = {}): DisplayError {
  return makeDisplayError(code, params);
}

export function formatDisplayError(error: DisplayError, locale: Locale = getLocale()): string {
  // Every error_* message takes string params; their generated types differ only by name.
  // The message is picked by the error code, so import/namespace cannot check its name.
  // oxlint-disable-next-line typescript/no-unsafe-type-assertion, import/namespace -- see above
  const format = m[`error_${error.code}`] as (
    inputs: Readonly<Record<string, string>>,
    options: { locale: Locale },
  ) => string;
  const list = new Intl.ListFormat(locale, { type: "conjunction" });
  const params = Object.fromEntries(
    Object.entries(error.params).map(([name, value]) => [name, list.format(splitList(value))]),
  );
  return format(params, { locale });
}

/** The items of a list param, which the backend separates with newlines. */
export function listParam(error: DisplayError, name: string): string[] {
  return splitList(error.params[name] ?? "");
}

function splitList(value: string): string[] {
  return value.split("\n").filter((item) => item !== "");
}

function isErrorCode(code: string): code is ErrorCode {
  return knownCodes.has(code);
}

/** Reads an AppError payload from a value from outside, keeping only its string params. */
export function asPayload(value: unknown): AppErrorPayload | undefined {
  if (!isRecord(value) || typeof value.code !== "string") return undefined;
  const params = isRecord(value.params)
    ? Object.fromEntries(
        Object.entries(value.params).filter(
          (entry): entry is [string, string] => typeof entry[1] === "string",
        ),
      )
    : {};
  const message = typeof value.message === "string" ? value.message : undefined;
  return { code: value.code, message, params };
}

/** The one place a DisplayError is made: the brand says its code has a message. */
function makeDisplayError(code: ErrorCode, params: Record<string, string> = {}): DisplayError {
  // oxlint-disable-next-line typescript/no-unsafe-type-assertion -- the brand is added only here
  return { code, params: { ...params } } as DisplayError;
}
