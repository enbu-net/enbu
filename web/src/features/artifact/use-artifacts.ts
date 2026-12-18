import { useState } from "react";
import { backend } from "../../lib/backend";
import type {
  ArtifactJoinRequest,
  ArtifactRecoveryPreview,
  ArtifactRow,
  DotenvEntry,
} from "../../lib/types";
import { useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";

export type ArtifactsView = ReturnType<typeof useArtifacts>;

export function useArtifacts(path: string, selection: string) {
  const args: [string, string] = [path, selection];
  const query = useQuery(JSON.stringify(args), () => backend.GetArtifacts(...args));
  const action = useAction();
  const [request, setRequest] = useState<ArtifactJoinRequest>();
  const [recovery, setRecovery] = useState<ArtifactRecoveryPreview>();
  // Once the workspace opens, the old request no longer represents pending approval.
  if (query.data && !query.error && request) setRequest(undefined);
  const enrollmentRequired = query.error?.code === "enrollment_required";
  // A failed read says nothing about approval, so keep the request to copy;
  // only enrollment_required offers a new one.
  const visibleRequest = query.error ? request : undefined;
  function apply(operation: () => Promise<void>) {
    return action.run(async () => {
      try {
        await operation();
      } finally {
        await query.reload();
      }
    });
  }
  const busy = action.busy || query.loading;
  const enroll = () => action.run(async () => setRequest(await backend.EnrollArtifact(...args)));
  return {
    data: query.error ? undefined : query.data,
    busy,
    error: action.error ?? query.error,
    join:
      !busy && (enrollmentRequired || visibleRequest)
        ? { request: visibleRequest, enroll: enrollmentRequired ? enroll : undefined }
        : undefined,
    inspectEnrollment: (document: string) => backend.InspectArtifactEnrollment(...args, document),
    admit: (document: string, device: string) =>
      apply(() => backend.AdmitArtifact(...args, document, device)),
    refresh: () => action.run(query.reload),
    track: (file: string, dotenv: boolean) =>
      apply(() =>
        dotenv ? backend.TrackDotenvArtifact(...args, file) : backend.TrackArtifact(...args, file),
      ),
    dotenvScope: JSON.stringify(args),
    readDotenv: (row: ArtifactRow) => backend.ReadArtifactDotenv(...args, row.id, row.path),
    saveDotenv: (row: ArtifactRow, revision: string, entries: DotenvEntry[]) =>
      backend.SaveArtifactDotenv(...args, row.id, row.path, revision, entries),
    remove: (row: ArtifactRow) =>
      apply(() => backend.RemoveArtifact(...args, row.id, row.path, row.base ?? [])),
    push: () => apply(() => backend.PushArtifacts(...args)),
    pull: (id: string, file: string) => apply(() => backend.PullArtifact(...args, id, file)),
    resolveCandidate: (item: string, chosen: string, reviewed: string[]) =>
      apply(() => backend.ResolveArtifactCandidate(...args, item, chosen, reviewed)),
    resumeManagement: (control: string) =>
      apply(() => backend.RetryArtifactControl(...args, control)),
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
