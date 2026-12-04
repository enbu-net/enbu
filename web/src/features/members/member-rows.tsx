import { useId, type ReactNode } from "react";
import { Shield, Trash2 } from "lucide-react";
import { Box, HStack, VStack, styled } from "styled-system/jsx";
import { Button, Input, Text } from "../../components/ui";
import type { JoinRequestInfo, MemberInfo } from "../../lib/types";
import { m } from "../../paraglide/messages";
import { initials } from "./initials";

export type Device = { name: string; fingerprint: string };

/** What people call a device: its own name, or its fingerprint when it has none. */
export function deviceLabel(device: Device | null): string {
  return device ? device.name || device.fingerprint : "";
}

/**
 * A device's name with its fingerprint, for a step that cannot be undone:
 * two devices may share a name.
 */
export function deviceWithFingerprint(device: Device | null): string {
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
export function nameTaken(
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

export function ApprovedNameField({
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

function DeviceAvatar({ device }: { device: Device }) {
  return (
    <Box
      w="38px"
      h="38px"
      flexShrink="0"
      borderRadius="full"
      bg="bg.muted"
      display="grid"
      placeItems="center"
      fontSize="xs"
      fontWeight="bold"
      aria-hidden="true"
    >
      {initials(device.name) || "?"}
    </Box>
  );
}

export function PendingRow({
  request,
  last = false,
  onApprove,
  onReject,
}: {
  request: JoinRequestInfo;
  last?: boolean;
  onApprove: (trigger: HTMLElement) => void;
  /** Deletes the request; left out when this device may not. */
  onReject?: (() => void) | undefined;
}) {
  const requested = new Date(request.requested_at);
  const time = Number.isNaN(requested.getTime()) ? "" : requested.toLocaleString();
  return (
    <RowShell last={last}>
      <DeviceAvatar device={request} />
      <DeviceText device={request} claimed detail={time ? m.members_requestedAt({ time }) : ""} />
      <HStack gap="2">
        {onReject && (
          <Button
            size="sm"
            variant="outline"
            title={m.members_rejectDescription()}
            onClick={onReject}
          >
            {m.members_reject()}
          </Button>
        )}
        <Button size="sm" onClick={(event) => onApprove(event.currentTarget)}>
          {m.members_approve()}
        </Button>
      </HStack>
    </RowShell>
  );
}

export function MemberRow({
  member,
  last = false,
  onRemove,
  onEditRoles,
}: {
  member: MemberInfo;
  last?: boolean;
  onRemove?: (trigger: HTMLElement) => void;
  /** Opens the member's roles; left out when this device cannot change them. */
  onEditRoles?: ((trigger: HTMLElement) => void) | undefined;
}) {
  return (
    <RowShell last={last}>
      <DeviceAvatar device={member} />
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
          {member.manages_members ? m.members_admin() : m.members_member()}
        </Box>
        {onEditRoles && (
          <Button
            size="sm"
            variant="ghost"
            aria-label={`${m.roles_open()}: ${deviceLabel(member)}`}
            onClick={(event) => onEditRoles(event.currentTarget)}
          >
            <Shield size={14} aria-hidden="true" />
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
