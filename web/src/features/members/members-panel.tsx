import { useRef, useState } from "react";
import { RefreshCw, UserPlus } from "lucide-react";
import { Box, HStack } from "styled-system/jsx";
import { Button, Heading, Spinner, Text } from "../../components/ui";
import { ConfirmDeleteDialog } from "../../components/confirm-delete-dialog";
import { FingerprintConfirmDialog } from "../../components/fingerprint-confirm-dialog";
import { ErrorAlert } from "../../components/error-alert";
import { SectionHeader } from "../../components/layout";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { InviteDialog } from "./invite-dialog";
import { RolesDialog } from "./roles-dialog";
import type { JoinRequestInfo, MemberInfo } from "../../lib/types";
import { m } from "../../paraglide/messages";
import {
  deviceWithFingerprint,
  nameTaken,
  ApprovedNameField,
  PendingRow,
  MemberRow,
} from "./member-rows";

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
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState<DisplayError | null>(null);
  // A member change whose re-encryption stopped part way is finished by
  // running it again, which re-encrypts only what is left.
  const [retry, setRetry] = useState<(() => Promise<void>) | null>(null);
  const approveTriggerRef = useRef<HTMLElement | null>(null);
  const removeTriggerRef = useRef<HTMLElement | null>(null);
  const rolesTriggerRef = useRef<HTMLElement | null>(null);
  const inviteTriggerRef = useRef<HTMLElement | null>(null);
  const [inviting, setInviting] = useState(false);
  // Only a device the policy lets manage members is offered member changes;
  // the policy still decides each one.
  const selfAdmin = members.some((member) => member.self && member.manages_members);
  const rolesMember = members.find((member) => member.device_id === editingRoles) ?? null;

  // The dialog closes whether or not the action worked; a failure is shown in
  // the panel, so the admin starts again from a fresh list instead of retrying
  // on a stale dialog.
  async function run(action: () => Promise<void>, close: () => void) {
    setBusy(true);
    setActionError(null);
    setRetry(null);
    try {
      await action();
    } catch (err) {
      const error = toDisplayError(err);
      setActionError(error);
      if (error.code === "reencrypt_incomplete") setRetry(() => action);
    } finally {
      close();
      setBusy(false);
    }
  }

  const shownError = actionError ?? error;
  const recoveryComplete = shownError?.code === "removal_write_race" && !hasRecoveryTargets;
  function dismissError() {
    setActionError(null);
    setRetry(null);
    onErrorDismiss();
  }
  return (
    <>
      <SectionHeader title={m.members_title()}>
        <HStack gap="2">
          {selfAdmin && (
            <Button
              size="sm"
              onClick={(event) => {
                inviteTriggerRef.current = event.currentTarget;
                setInviting(true);
              }}
            >
              <UserPlus size={14} aria-hidden="true" />
              {m.invite_action()}
            </Button>
          )}
          <Button
            size="sm"
            variant="outline"
            loading={loading}
            title={m.members_refreshDescription()}
            onClick={() => void onRefresh()}
          >
            <RefreshCw size={14} aria-hidden="true" />
            {m.members_refresh()}
          </Button>
        </HStack>
      </SectionHeader>
      {shownError && !recoveryComplete && (
        <Box mb="4">
          <ErrorAlert error={shownError} onDismiss={dismissError} />
          {retry && shownError === actionError && (
            <Button
              mt="2"
              size="sm"
              variant="outline"
              loading={busy}
              onClick={() => void run(retry, () => {})}
            >
              {m.members_retry()}
            </Button>
          )}
        </Box>
      )}
      {loading ? (
        <HStack role="status" py="8" justify="center">
          <Spinner size="sm" aria-hidden="true" />
          <Text color="fg.muted">{m.common_loading()}</Text>
        </HStack>
      ) : (
        <>
          {requests.length > 0 && (
            <Box mb="6">
              <Heading as="h3" size="md" fontWeight="bold" mb="1">
                {m.members_pendingTitle()}
              </Heading>
              <Text fontSize="sm" color="fg.muted" mb="3">
                {m.members_pendingHint()}
              </Text>
              <Box
                overflow="hidden"
                borderWidth="1px"
                borderColor="border.default"
                borderRadius="xl"
              >
                {requests.map((request, index) => (
                  <PendingRow
                    key={request.device_id}
                    request={request}
                    last={index === requests.length - 1}
                    onApprove={(trigger) => {
                      approveTriggerRef.current = trigger;
                      setApprovedName(request.name);
                      setApproving(request);
                    }}
                  />
                ))}
              </Box>
            </Box>
          )}
          {members.length === 0 ? (
            <Text color="fg.muted" textAlign="center" py="8">
              {m.members_empty()}
            </Text>
          ) : (
            <Box overflow="hidden" borderWidth="1px" borderColor="border.default" borderRadius="xl">
              {members.map((member, index) => (
                <MemberRow
                  key={member.device_id}
                  member={member}
                  last={index === members.length - 1}
                  onRemove={(trigger) => {
                    removeTriggerRef.current = trigger;
                    setRemoving(member);
                  }}
                  onEditRoles={
                    selfAdmin
                      ? (trigger) => {
                          rolesTriggerRef.current = trigger;
                          setEditingRoles(member.device_id);
                        }
                      : undefined
                  }
                />
              ))}
            </Box>
          )}
        </>
      )}
      <FingerprintConfirmDialog
        open={approving !== null}
        title={m.members_approveTitle()}
        fingerprint={approving?.fingerprint ?? ""}
        warning={m.members_approveWarning()}
        acknowledgeLabel={m.members_fingerprintMatches()}
        pasteLabel={m.members_pasteFingerprint()}
        cancelLabel={m.members_cancel()}
        confirmLabel={m.members_approve()}
        loading={busy}
        triggerRef={approveTriggerRef}
        onClose={() => setApproving(null)}
        onConfirm={() => {
          const target = approving;
          if (!target) return;
          return run(
            () => onApprove(target.device_id, approvedName.trim()),
            () => setApproving(null),
          );
        }}
      >
        <ApprovedNameField
          value={approvedName}
          onChange={setApprovedName}
          taken={nameTaken(approvedName, approving, members, requests)}
        />
      </FingerprintConfirmDialog>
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
