import { useId, useRef, useState, type ReactNode } from "react";
import { RefreshCw, Shield, ShieldOff, Trash2, UserPlus } from "lucide-react";
import { Box, HStack, VStack, styled } from "styled-system/jsx";
import { Button, Heading, Input, Spinner, Text } from "../../components/ui";
import { ConfirmDeleteDialog } from "../../components/confirm-delete-dialog";
import { FingerprintConfirmDialog } from "../../components/fingerprint-confirm-dialog";
import { ErrorAlert } from "../../components/error-alert";
import { SectionHeader } from "../../components/layout";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { InviteDialog } from "./invite-dialog";
import type { JoinRequestInfo, MemberInfo } from "../../lib/types";
import { m } from "../../paraglide/messages";

export function MembersPanel({
  members,
  requests,
  loading,
  error,
  hasRecoveryTargets = true,
  onSync,
  onApprove,
  onRemove,
  onSetAdmin,
  onErrorDismiss,
}: {
  members: MemberInfo[];
  requests: JoinRequestInfo[];
  loading: boolean;
  error: DisplayError | null;
  hasRecoveryTargets?: boolean;
  onSync: () => void | Promise<void>;
  /** name is what the admin calls the member. */
  onApprove: (deviceID: string, name: string) => Promise<void>;
  onRemove: (deviceID: string) => Promise<void>;
  onSetAdmin: (deviceID: string, admin: boolean) => Promise<void>;
  onErrorDismiss: () => void;
}) {
  const [approving, setApproving] = useState<JoinRequestInfo | null>(null);
  const [approvedName, setApprovedName] = useState("");
  const [removing, setRemoving] = useState<MemberInfo | null>(null);
  const [granting, setGranting] = useState<MemberInfo | null>(null);
  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState<DisplayError | null>(null);
  const approveTriggerRef = useRef<HTMLElement | null>(null);
  const removeTriggerRef = useRef<HTMLElement | null>(null);
  const grantTriggerRef = useRef<HTMLElement | null>(null);
  const inviteTriggerRef = useRef<HTMLElement | null>(null);
  const [inviting, setInviting] = useState(false);
  // Only an admin can change who is an admin.
  const selfAdmin = members.some((member) => member.self && member.admin);

  // The dialog closes whether or not the action worked; a failure is shown in
  // the panel, so the admin starts again from a fresh list instead of retrying
  // on a stale dialog.
  async function run(action: () => Promise<void>, close: () => void) {
    setBusy(true);
    setActionError(null);
    try {
      await action();
    } catch (err) {
      setActionError(toDisplayError(err));
    } finally {
      close();
      setBusy(false);
    }
  }

  const shownError = actionError ?? error;
  const recoveryComplete = shownError?.code === "removal_write_race" && !hasRecoveryTargets;
  function dismissError() {
    setActionError(null);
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
            title={m.dashboard_syncDescription()}
            onClick={() => void onSync()}
          >
            <RefreshCw size={14} />
            {m.dashboard_sync()}
          </Button>
        </HStack>
      </SectionHeader>
      {shownError && !recoveryComplete && (
        <Box mb="4">
          <ErrorAlert error={shownError} onDismiss={dismissError} />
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
                  onToggleAdmin={
                    selfAdmin
                      ? (trigger) => {
                          if (member.admin) {
                            void run(
                              () => onSetAdmin(member.device_id, false),
                              () => {},
                            );
                            return;
                          }
                          // Granting admin is as sensitive as approving a device.
                          grantTriggerRef.current = trigger;
                          setGranting(member);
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
      <FingerprintConfirmDialog
        open={granting !== null}
        title={m.members_grantAdminTitle()}
        fingerprint={granting?.fingerprint ?? ""}
        warning={m.members_grantAdminWarning()}
        acknowledgeLabel={m.members_fingerprintConfirmed()}
        cancelLabel={m.members_cancel()}
        confirmLabel={m.members_makeAdmin()}
        loading={busy}
        triggerRef={grantTriggerRef}
        onClose={() => setGranting(null)}
        onConfirm={() => {
          const target = granting;
          if (!target) return;
          return run(
            () => onSetAdmin(target.device_id, true),
            () => setGranting(null),
          );
        }}
      />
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

type Device = { name: string; fingerprint: string };

/** What people call a device: its own name, or its fingerprint when it has none. */
export function deviceLabel(device: Device | null): string {
  return device ? device.name || device.fingerprint : "";
}

/**
 * A device's name with its fingerprint, for a step that cannot be undone:
 * two devices may share a name.
 */
function deviceWithFingerprint(device: Device | null): string {
  if (!device) return "";
  return device.name ? `${device.name} (${device.fingerprint})` : device.fingerprint;
}

/**
 * A device's name above its fingerprint. The name is only what the device
 * calls itself, so the fingerprint stays in view for comparing.
 */
function DeviceText({
  device,
  detail,
  claimed = false,
}: {
  device: Device;
  detail: string;
  /** The name is only the device's own claim, not an admin's. */
  claimed?: boolean;
}) {
  return (
    <Box minW="0">
      <Text fontWeight="semibold" fontSize="sm" truncate>
        {device.name || device.fingerprint}
        {claimed && device.name && (
          <styled.span fontWeight="normal" fontSize="2xs" color="fg.muted">
            {` (${m.members_claimedName()})`}
          </styled.span>
        )}
      </Text>
      <Text fontSize="2xs" color="fg.muted">
        {device.name && <styled.span fontFamily="mono">{device.fingerprint}</styled.span>}
        {device.name && detail ? " · " : ""}
        {detail}
      </Text>
    </Box>
  );
}

/**
 * Whether another member or request goes by name, which is how a device
 * pretends to be someone the admin knows.
 */
function nameTaken(
  name: string,
  request: JoinRequestInfo | null,
  members: MemberInfo[],
  requests: JoinRequestInfo[],
): boolean {
  if (!request) return false;
  // An empty field keeps the name the device asked for.
  const wanted = (name.trim() || request.name).trim().toLowerCase();
  if (!wanted) return false;
  return [...members, ...requests].some(
    (other) => other.device_id !== request.device_id && other.name.trim().toLowerCase() === wanted,
  );
}

function ApprovedNameField({
  value,
  onChange,
  taken,
}: {
  value: string;
  onChange: (value: string) => void;
  taken: boolean;
}) {
  const id = useId();
  return (
    <VStack alignItems="stretch" gap="1" mt="4">
      <styled.label htmlFor={id} fontSize="sm" fontWeight="semibold">
        {m.members_memberName()}
      </styled.label>
      <Input
        id={id}
        value={value}
        maxLength={64}
        onChange={(event) => onChange(event.target.value)}
        h="auto"
        minH="38px"
        borderColor="border.default"
        borderRadius="md"
      />
      <Text fontSize="sm" color="fg.muted">
        {m.members_memberNameHint()}
      </Text>
      {taken && (
        <Text fontSize="sm" color="status.danger" role="alert">
          {m.members_nameTaken()}
        </Text>
      )}
    </VStack>
  );
}

function RowShell({ last, children }: { last: boolean; children: ReactNode }) {
  return (
    <Box
      w="full"
      minH="64px"
      display="grid"
      gridTemplateColumns="auto minmax(0,1fr) auto"
      alignItems="center"
      gap="3"
      px="4"
      py="3"
      color="fg.default"
      bg="transparent"
      borderBottomWidth={last ? "0" : "1px"}
      borderColor="border.default"
      textAlign="left"
    >
      {children}
    </Box>
  );
}

function FingerprintAvatar({ fingerprint }: { fingerprint: string }) {
  return (
    <Box
      w="38px"
      h="38px"
      borderRadius="full"
      bg="bg.muted"
      display="grid"
      placeItems="center"
      fontFamily="mono"
      fontSize="xs"
    >
      {fingerprint.slice(0, 2).toUpperCase()}
    </Box>
  );
}

export function PendingRow({
  request,
  last = false,
  onApprove,
}: {
  request: JoinRequestInfo;
  last?: boolean;
  onApprove: (trigger: HTMLElement) => void;
}) {
  const requested = new Date(request.requested_at);
  const time = Number.isNaN(requested.getTime()) ? "" : requested.toLocaleString();
  return (
    <RowShell last={last}>
      <FingerprintAvatar fingerprint={request.fingerprint} />
      <DeviceText device={request} claimed detail={time ? m.members_requestedAt({ time }) : ""} />
      <Button size="sm" onClick={(event) => onApprove(event.currentTarget)}>
        {m.members_approve()}
      </Button>
    </RowShell>
  );
}

export function MemberRow({
  member,
  last = false,
  onRemove,
  onToggleAdmin,
}: {
  member: MemberInfo;
  last?: boolean;
  onRemove?: (trigger: HTMLElement) => void;
  /** Grants or revokes admin; left out when this device cannot. */
  onToggleAdmin?: (trigger: HTMLElement) => void;
}) {
  return (
    <RowShell last={last}>
      <FingerprintAvatar fingerprint={member.fingerprint} />
      <DeviceText device={member} detail={member.self ? m.members_you() : ""} />
      <HStack gap="2">
        <Box
          px="2"
          py="1"
          bg="bg.muted"
          borderWidth="1px"
          borderColor="border.default"
          borderRadius="full"
          color="fg.muted"
          fontSize="2xs"
        >
          {member.admin ? m.members_admin() : m.members_member()}
        </Box>
        {onToggleAdmin && (
          <Button
            size="sm"
            variant="ghost"
            aria-label={`${member.admin ? m.members_revokeAdmin() : m.members_makeAdmin()}: ${deviceLabel(member)}`}
            onClick={(event) => onToggleAdmin(event.currentTarget)}
          >
            {member.admin ? (
              <ShieldOff size={14} aria-hidden="true" />
            ) : (
              <Shield size={14} aria-hidden="true" />
            )}
          </Button>
        )}
        {onRemove && !member.self && (
          <Button
            size="sm"
            variant="ghost"
            aria-label={`${m.members_remove()}: ${deviceLabel(member)}`}
            onClick={(event) => onRemove(event.currentTarget)}
          >
            <Trash2 size={14} aria-hidden="true" />
          </Button>
        )}
      </HStack>
    </RowShell>
  );
}

export function MemberAvatar({ username }: { username: string }) {
  return (
    <Box position="relative" w="38px" h="38px" flexShrink="0">
      <Box
        position="absolute"
        inset="0"
        display="grid"
        placeItems="center"
        color="accent.text"
        bg="accent.subtle"
        borderRadius="full"
        fontSize="2xs"
        fontWeight="extrabold"
      >
        {username.slice(0, 2).toUpperCase()}
      </Box>
      <img
        src={`https://avatars.githubusercontent.com/${encodeURIComponent(username)}?size=76`}
        width={38}
        height={38}
        loading="lazy"
        alt=""
        style={{ position: "absolute", inset: 0, borderRadius: "50%" }}
        onError={(event) => {
          event.currentTarget.style.display = "none";
        }}
      />
    </Box>
  );
}
