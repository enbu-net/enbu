import { backend } from "../../lib/backend";
import { useQuery } from "../../lib/use-query";

export function useArtifactHistory(path: string, selection: string, id: string) {
  return useQuery(JSON.stringify([path, selection, id]), () =>
    backend.GetArtifactHistory(path, selection, id),
  );
}
