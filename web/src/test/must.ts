/** The value, or a thrown error naming what was missing: a test's `!` that fails loudly. */
export function defined<T>(value: T | null | undefined, what = "value"): T {
  if (value === null || value === undefined) throw new Error(`expected a ${what}`);
  return value;
}

/** The item at index, or a thrown error when the list is shorter. */
export function nth<T>(list: ArrayLike<T>, index: number): T {
  return defined(list[index], `item ${index}`);
}
