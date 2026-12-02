import { useState } from "react";
import { backend } from "../../lib/backend";
import { useQuery } from "../../lib/use-query";

/** The name this device asks to join under: the suggested one until the person edits it. */
export function useDeviceName() {
  const suggested = useQuery("device-name", () => backend.SuggestDeviceName().catch(() => ""));
  const [edited, setEdited] = useState<string | null>(null);
  return [edited ?? suggested.data ?? "", setEdited] as const;
}
