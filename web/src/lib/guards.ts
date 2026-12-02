/** Type guards that narrow values from outside (JSON, the DOM, the host) without a cast. */

/** Whether value is one of the given strings. */
export function isOneOf<const T extends string>(values: readonly T[], value: unknown): value is T {
  return values.some((item) => item === value);
}

/** Whether value is a plain object whose keys can be read. */
export function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}
