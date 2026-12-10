import { useState } from "react";
import { toDisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type {
  IdentityDiagnosis,
  JoinRequestInfo,
  MemberInfo,
  RemovalReview,
} from "../../lib/types";
import { firstError, useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";
import type { Membership } from "./membership";

/** Reads the members and the join requests together. */
export async function loadMembership(): Promise<Membership> {
  const [members, requests] = await Promise.all([
    backend.ListMembers(),
    backend.ListJoinRequests(),
  ]);
  return { members, requests };
}

/** The members and pending join requests of the selected repository (none for no repository). */
export function useMembership(repoPath: string) {
  return useQuery(repoPath || null, loadMembership);
}

/**
 * Approving, rejecting and removing members; each reads the members again. A removal
 * that raced a write hands the revisions to recover to onRecovery.
 */
export function useMemberActions(
  refresh: () => Promise<void>,
  onRecovery: (targets: string) => void,
) {
  return {
    approve: async (deviceID: string, name: string) => {
      await backend.ApproveMember(deviceID, name);
      await refresh();
    },
    reject: async (deviceID: string) => {
      await backend.RejectJoinRequest(deviceID);
      await refresh();
    },
    /** Deletes the requests of the default age and those dated ahead; returns how many. */
    deleteOldRequests: async () => {
      try {
        return await backend.DeleteOldJoinRequests(0);
      } finally {
        await refresh();
      }
    },
    remove: async (deviceID: string) => {
      try {
        await backend.RemoveMember(deviceID);
      } catch (err) {
        const error = toDisplayError(err);
        if (error.code === "removal_write_race" && error.params.targets) {
          onRecovery(error.params.targets);
        }
        throw err;
      } finally {
        await refresh();
      }
    },
  };
}

/** The workspace roles a member may hold, and giving or taking one. */
export function useWorkspaceRoles(member: MemberInfo, onChanged: () => Promise<void>) {
  const query = useQuery("roles", async () =>
    (await backend.ListRoles()).filter((role) => role.scope === "workspace"),
  );
  const action = useAction();
  return {
    roles: query.data ?? [],
    busy: action.busy,
    ...firstError(action, query),
    toggle: (role: string, on: boolean) =>
      action.run(async () => {
        await backend.SetRoles(member.device_id, "", [{ role, on }]);
        await onChanged();
      }),
  };
}

/** This device's keys and, on request, the hardware check of `enbu doctor`. */
export function useDeviceIdentity(repoPath: string) {
  const identity = useQuery(repoPath || null, () => backend.GetIdentity());
  const [diagnosis, setDiagnosis] = useState<IdentityDiagnosis | null>(null);
  const action = useAction();
  return {
    info: identity.data ?? null,
    diagnosis,
    busy: action.busy,
    ...firstError(action, identity),
    diagnose: () => action.run(async () => setDiagnosis(await backend.DiagnoseIdentity())),
  };
}

/** Reviews a revision a removal raced, and applies it against a baseline. */
export function useRemovalReview(resource: string, revision: string, onApplied: () => void) {
  const [preview, setPreview] = useState<RemovalReview | null>(null);
  const action = useAction();
  return {
    ...action,
    preview,
    review: async (baseline: string) => {
      const failed = await action.run(async () => {
        setPreview(await backend.ReviewRemovedRevision(resource, revision, baseline));
        if (baseline) onApplied();
      });
      if (failed) setPreview(null);
    },
  };
}

/** The code that invites another device into the workspace. */
export function useInviteCode() {
  return useQuery("invite", () => backend.InviteCode());
}

const noop = () => {};

/**
 * Rejecting a join request and deleting old ones, offered only to a device
 * that manages members and only when the panel was given the actions.
 */
export function useRequestCleanup(
  admin: boolean,
  run: (action: () => Promise<void>, close: () => void) => Promise<void>,
  onReject: ((deviceID: string) => Promise<void>) | undefined,
  onDeleteOldRequests: (() => Promise<number>) | undefined,
) {
  const [deleted, setDeleted] = useState<number | null>(null);
  return {
    deleted,
    dismiss: () => setDeleted(null),
    reject:
      admin && onReject
        ? (request: JoinRequestInfo) => void run(() => onReject(request.device_id), noop)
        : undefined,
    deleteOld:
      admin && onDeleteOldRequests
        ? () => void run(async () => setDeleted(await onDeleteOldRequests()), noop)
        : undefined,
  };
}
