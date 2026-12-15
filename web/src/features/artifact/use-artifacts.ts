import { useState } from "react";
import { backend } from "../../lib/backend";
import type { ArtifactJoinRequest, ArtifactRecoveryPreview, ArtifactRow } from "../../lib/types";
import { useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";

export type ArtifactsView = ReturnType<typeof useArtifacts>;

export function useArtifacts(path: string, selection: string) {
  const args: [string, string] = [path, selection];
  const query = useQuery(JSON.stringify(args), () => backend.GetArtifacts(...args));
  const action = useAction();
  const [request, setRequest] = useState<ArtifactJoinRequest>();
  const [recovery, setRecovery] = useState<ArtifactRecoveryPreview>();
  function apply(operation: () => Promise<void>) {
    return action.run(async () => {
      try {
        await operation();
      } finally {
        await query.reload();
      }
    });
  }
  return {
    data: query.error ? undefined : query.data,
    busy: action.busy || query.loading,
    error: action.error ?? query.error,
    enrollmentRequired: query.error?.code === "enrollment_required",
    request,
    enroll: () => action.run(async () => setRequest(await backend.EnrollArtifact(...args))),
    inspectEnrollment: (document: string) => backend.InspectArtifactEnrollment(...args, document),
    admit: (document: string, device: string) =>
      apply(() => backend.AdmitArtifact(...args, document, device)),
    refresh: () => action.run(query.reload),
    track: (file: string) => apply(() => backend.TrackArtifact(...args, file)),
    remove: (row: ArtifactRow) =>
      apply(() => backend.RemoveArtifact(...args, row.id, row.path, row.base ?? [])),
    push: () => apply(() => backend.PushArtifacts(...args)),
    pull: (id: string, file: string) => apply(() => backend.PullArtifact(...args, id, file)),
    resolveCandidate: (item: string, chosen: string, reviewed: string[]) =>
      apply(() => backend.ResolveArtifactCandidate(...args, item, chosen, reviewed)),
    resolve: (selected: string, heads: string[]) =>
      apply(() => backend.ResolveArtifactControl(...args, selected, heads)),
    recovery,
    previewRecovery: (commit: string) =>
      action.run(async () => {
        setRecovery(await backend.PreviewArtifactRecovery(...args, commit));
      }),
    cancelRecovery: () => setRecovery(undefined),
    recover: (commit: string) => {
      setRecovery(undefined);
      return apply(() => backend.RecoverArtifact(...args, commit));
    },
  };
}
