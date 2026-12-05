import { useRef, useState } from "react";
import { ConfirmDeleteDialog } from "../../components/confirm-delete-dialog";
import type { DisplayError } from "../../lib/app-error";
import { FewAdminsHint } from "./few-admins-hint";
import { NearLimitHint } from "./near-limit-hint";
import { InviteDialog } from "./invite-dialog";
import { RolesDialog } from "./roles-dialog";
import type { JoinRequestInfo, MemberInfo } from "../../lib/types";
import { LoadingStatus } from "../../components/list";
import { m } from "../../paraglide/messages";
import { deviceWithFingerprint } from "./member-rows";
import {
  ApproveDialog,
  DeletedRequests,
  MemberList,
  MembersError,
  MembersHeader,
  PendingRequests,
} from "./members-sections";
import { useMemberAction } from "./use-member-action";
import { useRequestCleanup } from "./use-membership";

export function MembersPanel({
  members,
  requests,
  loading,
  error,
  hasRecoveryTargets = true,
  onRefresh,
  onApprove,
  onReject,
  onDeleteOldRequests,
  onRemove,
  onRolesChanged,
  onErrorDismiss,
}: {
  members: MemberInfo[];
  requests: JoinRequestInfo[];
  loading: boolean;
  error: DisplayError | null;
  hasRecoveryTargets?: boolean;
  /** Reloads the member list and join requests. */
  onRefresh: () => void | Promise<void>;
  /** name is what the admin calls the member. */
  onApprove: (deviceID: string, name: string) => Promise<void>;
  onReject?: ((deviceID: string) => Promise<void>) | undefined;
  /** Deletes old join requests; resolves to how many it deleted. */
  onDeleteOldRequests?: (() => Promise<number>) | undefined;
  onRemove: (deviceID: string) => Promise<void>;
  /** Called after a member's roles changed, to reload the list. */
  onRolesChanged: () => Promise<void>;
  onErrorDismiss: () => void;
}) {
  const [approving, setApproving] = useState<JoinRequestInfo | null>(null);
  const [approvedName, setApprovedName] = useState("");
  const [removing, setRemoving] = useState<MemberInfo | null>(null);
  const [editingRoles, setEditingRoles] = useState<string | null>(null);
  const { busy, actionError, retry, run, dismiss: dismissError } = useMemberAction(onErrorDismiss);
  const approveTriggerRef = useRef<HTMLElement | null>(null);
  const removeTriggerRef = useRef<HTMLElement | null>(null);
  const rolesTriggerRef = useRef<HTMLElement | null>(null);
  const inviteTriggerRef = useRef<HTMLElement | null>(null);
  const [inviting, setInviting] = useState(false);
  // Only a device the policy lets manage members is offered member changes;
  // the policy still decides each one.
  const selfAdmin = members.some((member) => member.self && member.manages_members);
  const rolesMember = members.find((member) => member.device_id === editingRoles) ?? null;

  const cleanup = useRequestCleanup(selfAdmin, run, onReject, onDeleteOldRequests);
  const shownError = actionError ?? error;
  const recoveryComplete = shownError?.code === "removal_write_race" && !hasRecoveryTargets;
  return (
    <>
      <MembersHeader
        canInvite={selfAdmin}
        loading={loading}
        onInvite={(trigger) => {
          inviteTriggerRef.current = trigger;
          setInviting(true);
        }}
        onRefresh={() => void onRefresh()}
        onDeleteOldRequests={cleanup.deleteOld}
      />
      <DeletedRequests count={cleanup.deleted} onDismiss={cleanup.dismiss} />
      {shownError && !recoveryComplete && (
        <MembersError
          error={shownError}
          busy={busy}
          onDismiss={dismissError}
          onRetry={
            retry && shownError === actionError ? () => void run(retry, () => {}) : undefined
          }
        />
      )}
      {loading ? (
        <LoadingStatus />
      ) : (
        <>
          <PendingRequests
            requests={requests}
            onApprove={(request, trigger) => {
              approveTriggerRef.current = trigger;
              setApprovedName(request.name);
              setApproving(request);
            }}
            onReject={cleanup.reject}
          />
          {selfAdmin && <FewAdminsHint members={members} />}
          {selfAdmin && <NearLimitHint />}
          <MemberList
            members={members}
            onRemove={(member, trigger) => {
              removeTriggerRef.current = trigger;
              setRemoving(member);
            }}
            onEditRoles={
              selfAdmin
                ? (member, trigger) => {
                    rolesTriggerRef.current = trigger;
                    setEditingRoles(member.device_id);
                  }
                : undefined
            }
          />
        </>
      )}
      <ApproveDialog
        request={approving}
        name={approvedName}
        members={members}
        requests={requests}
        busy={busy}
        triggerRef={approveTriggerRef}
        onNameChange={setApprovedName}
        onClose={() => setApproving(null)}
        onConfirm={() => {
          const target = approving;
          if (!target) return;
          return run(
            () => onApprove(target.device_id, approvedName.trim()),
            () => setApproving(null),
          );
        }}
      />
      {rolesMember && (
        <RolesDialog
          member={rolesMember}
          triggerRef={rolesTriggerRef}
          onChanged={onRolesChanged}
          onClose={() => setEditingRoles(null)}
        />
      )}
      <InviteDialog
        open={inviting}
        triggerRef={inviteTriggerRef}
        onClose={() => setInviting(false)}
      />
      <ConfirmDeleteDialog
        open={removing !== null}
        title={m.members_removeTitle({ name: deviceWithFingerprint(removing) })}
        description={m.members_removeHint()}
        cancelLabel={m.members_cancel()}
        confirmLabel={m.members_remove()}
        loading={busy}
        triggerRef={removeTriggerRef}
        onClose={() => setRemoving(null)}
        onConfirm={() => {
          const target = removing;
          if (!target) return;
          return run(
            () => onRemove(target.device_id),
            () => setRemoving(null),
          );
        }}
      />
    </>
  );
}
