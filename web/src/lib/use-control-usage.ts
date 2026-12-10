import { backend } from "./backend";
import type { ControlUsage } from "./types";
import { useQuery } from "./use-query";

/** How close the member history of the workspace at key is to its limits; undefined until read, or when it cannot be. */
export function useControlUsage(key: string | null): ControlUsage | undefined {
  return useQuery(key === null ? null : `control-usage:${key}`, () =>
    backend.ControlUsage().catch(() => undefined),
  ).data;
}
