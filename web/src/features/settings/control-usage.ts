import type { ControlUsage } from "../../lib/types";

function share(n: number, max: number): number {
  return max > 0 ? n / max : 0;
}

/** The larger share of either limit the member history takes, as a whole percent. */
export function usagePercent(usage: ControlUsage): number {
  return Math.floor(
    100 * Math.max(share(usage.controls, usage.max_controls), share(usage.bytes, usage.max_bytes)),
  );
}
