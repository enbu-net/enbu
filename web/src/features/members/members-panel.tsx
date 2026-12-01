import { useRef, useState } from "react";
import { HStack } from "styled-system/jsx";
import { Spinner, Text } from "../../components/ui";
import { ConfirmDeleteDialog } from "../../components/confirm-delete-dialog";
import type { DisplayError } from "../../lib/app-error";
import { InviteDialog } from "./invite-dialog";
import { RolesDialog } from "./roles-dialog";
import type { JoinRequestInfo, MemberInfo } from "../../lib/types";
import { m } from "../../paraglide/messages";
import { deviceWithFingerprint } from "./member-rows";
import {
  ApproveDialog,
  MemberList,
  MembersError,
  MembersHeader,
  PendingRequests,
  useMemberAction,
} from "./members-sections";

export function MembersPanel({
  members,
  requests,
  loading,
  error,
  hasRecoveryTargets = true,
  onRefresh,
  onApprove,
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
      />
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
        <HStack role="status" py="8" justify="center">
          <Spinner size="sm" aria-hidden="true" />
          <Text color="fg.muted">{m.common_loading()}</Text>
        </HStack>
      ) : (
        <>
          <PendingRequests
            requests={requests}
            onApprove={(request, trigger) => {
              approveTriggerRef.current = trigger;
              setApprovedName(request.name);
              setApproving(request);
            }}
          />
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
