import { useState, type RefObject } from "react";
import { RefreshCw, UserPlus } from "lucide-react";
import { Box, HStack } from "styled-system/jsx";
import { Button, Heading, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { Notice } from "../../components/notice";
import { FingerprintConfirmDialog } from "../../components/fingerprint-confirm-dialog";
import { SectionHeader } from "../../components/layout";
import { type DisplayError } from "../../lib/app-error";
import type { JoinRequestInfo, MemberInfo } from "../../lib/types";
import { useAction } from "../../lib/use-action";
import { List } from "../../components/list";
import { m } from "../../paraglide/messages";
import { ApprovedNameField, MemberRow, nameTaken, PendingRow } from "./member-rows";

/**
 * The title of the member list, with inviting and deleting old join requests
 * (for an admin) and refreshing.
 */
export function MembersHeader({
  canInvite,
  loading,
  onInvite,
  onRefresh,
  onDeleteOldRequests,
}: {
  canInvite: boolean;
  loading: boolean;
  onInvite: (trigger: HTMLElement) => void;
  onRefresh: () => void;
  onDeleteOldRequests?: (() => void) | undefined;
}) {
  return (
    <SectionHeader title={m.members_title()}>
      <HStack gap="2">
        {onDeleteOldRequests && (
          <Button
            size="sm"
            variant="outline"
            title={m.members_deleteOldRequestsDescription()}
            onClick={onDeleteOldRequests}
          >
            {m.members_deleteOldRequests()}
          </Button>
        )}
        {canInvite && (
          <Button size="sm" onClick={(event) => onInvite(event.currentTarget)}>
            <UserPlus size={14} aria-hidden="true" />
            {m.invite_action()}
          </Button>
        )}
        <Button
          size="sm"
          variant="outline"
          loading={loading}
          title={m.members_refreshDescription()}
          onClick={onRefresh}
        >
          <RefreshCw size={14} aria-hidden="true" />
          {m.members_refresh()}
        </Button>
      </HStack>
    </SectionHeader>
  );
}

/** How many join requests the admin just deleted, until dismissed. */
export function DeletedRequests({
  count,
  onDismiss,
}: {
  count: number | null;
  onDismiss: () => void;
}) {
  if (count === null) return null;
  return <Notice onDismiss={onDismiss}>{m.members_deletedRequests({ count })}</Notice>;
}

/** A failure of the panel, with a retry for a member change that stopped part way. */
export function MembersError({
  error,
  busy,
  onDismiss,
  onRetry,
}: {
  error: DisplayError;
  busy: boolean;
  onDismiss: () => void;
  onRetry?: (() => void) | undefined;
}) {
  return (
    <Box mb="4">
      <ErrorAlert error={error} onDismiss={onDismiss} />
      {onRetry && (
        <Button mt="2" size="sm" variant="outline" loading={busy} onClick={onRetry}>
          {m.members_retry()}
        </Button>
      )}
    </Box>
  );
}

/** The devices that asked to join, each with the way to approve it, or reject it for an admin. */
export function PendingRequests({
  requests,
  onApprove,
  onReject,
}: {
  requests: JoinRequestInfo[];
  onApprove: (request: JoinRequestInfo, trigger: HTMLElement) => void;
  onReject?: ((request: JoinRequestInfo) => void) | undefined;
}) {
  if (requests.length === 0) return null;
  return (
    <Box mb="6">
      <Heading as="h3" size="md" fontWeight="bold" mb="1">
        {m.members_pendingTitle()}
      </Heading>
      <Text fontSize="sm" color="fg.muted" mb="3">
        {m.members_pendingHint()}
      </Text>
      <List>
        {requests.map((request, index) => (
          <PendingRow
            key={request.device_id}
            request={request}
            last={index === requests.length - 1}
            onApprove={(trigger) => onApprove(request, trigger)}
            onReject={onReject && (() => onReject(request))}
          />
        ))}
      </List>
    </Box>
  );
}

/** The members, each with removal and, for an admin, role editing. */
export function MemberList({
  members,
  onRemove,
  onEditRoles,
}: {
  members: MemberInfo[];
  onRemove: (member: MemberInfo, trigger: HTMLElement) => void;
  onEditRoles?: ((member: MemberInfo, trigger: HTMLElement) => void) | undefined;
}) {
  if (members.length === 0) {
    return (
      <Text color="fg.muted" textAlign="center" py="8">
        {m.members_empty()}
      </Text>
    );
  }
  return (
    <List>
      {members.map((member, index) => (
        <MemberRow
          key={member.device_id}
          member={member}
          last={index === members.length - 1}
          onRemove={(trigger) => onRemove(member, trigger)}
          onEditRoles={onEditRoles && ((trigger) => onEditRoles(member, trigger))}
        />
      ))}
    </List>
  );
}

/** Approves a join request once the fingerprint matches, under the name the admin gives it. */
export function ApproveDialog({
  request,
  name,
  members,
  requests,
  busy,
  triggerRef,
  onNameChange,
  onClose,
  onConfirm,
}: {
  request: JoinRequestInfo | null;
  name: string;
  members: MemberInfo[];
  requests: JoinRequestInfo[];
  busy: boolean;
  triggerRef: RefObject<HTMLElement | null>;
  onNameChange: (name: string) => void;
  onClose: () => void;
  onConfirm: () => void | Promise<void>;
}) {
  return (
    <FingerprintConfirmDialog
      open={request !== null}
      title={m.members_approveTitle()}
      fingerprint={request?.fingerprint ?? ""}
      warning={m.members_approveWarning()}
      acknowledgeLabel={m.members_fingerprintMatches()}
      pasteLabel={m.members_pasteFingerprint()}
      cancelLabel={m.members_cancel()}
      confirmLabel={m.members_approve()}
      loading={busy}
      triggerRef={triggerRef}
      onClose={onClose}
      onConfirm={onConfirm}
    >
      <ApprovedNameField
        value={name}
        onChange={onNameChange}
        taken={nameTaken(name, request, members, requests)}
      />
    </FingerprintConfirmDialog>
  );
}

/**
 * Runs a member change from a dialog. The dialog closes whether or not the
 * change worked; a failure is shown in the panel, so the admin starts again
 * from a fresh list instead of retrying on a stale dialog. A change whose
 * re-encryption stopped part way is finished by running it again, which
 * re-encrypts only what is left.
 */
export function useMemberAction(onErrorDismiss: () => void) {
  const { busy, error: actionError, setError, run: act } = useAction();
  const [retry, setRetry] = useState<(() => Promise<void>) | null>(null);
  async function run(action: () => Promise<void>, close: () => void) {
    setRetry(null);
    const failed = await act(action);
    if (failed?.code === "reencrypt_incomplete") setRetry(() => action);
    close();
  }
  function dismiss() {
    setError(null);
    setRetry(null);
    onErrorDismiss();
  }
  return { busy, actionError, retry, run, dismiss };
}
