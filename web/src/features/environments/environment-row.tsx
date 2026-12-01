import { useState } from "react";
import { Layers3, Lock, Pencil, Trash2, Users } from "lucide-react";
import { HStack, VStack, styled } from "styled-system/jsx";
import { Badge, Button, Input, Text } from "../../components/ui";
import type { EnvInfo } from "../../lib/types";
import { m } from "../../paraglide/messages";

export function PurgeEarlier({
  busy,
  onPurge,
}: {
  busy: boolean;
  /** Resolves true when the revisions were deleted, so the field clears. */
  onPurge: (incarnation: string) => Promise<boolean>;
}) {
  const [incarnation, setIncarnation] = useState("");
  return (
    <VStack mt="6" alignItems="stretch" gap="2">
      <Text fontWeight="semibold">{m.environments_purgeEarlierTitle()}</Text>
      <Text fontSize="sm" color="fg.muted">
        {m.environments_purgeEarlierDescription()}
      </Text>
      <styled.form
        display="flex"
        gap="2"
        onSubmit={(event) => {
          event.preventDefault();
          void onPurge(incarnation.trim()).then((done) => done && setIncarnation(""));
        }}
      >
        <Input
          aria-label={m.environments_incarnation()}
          placeholder={m.environments_incarnation()}
          autoComplete="off"
          spellCheck={false}
          value={incarnation}
          onChange={(event) => setIncarnation(event.target.value)}
        />
        <Button
          type="submit"
          variant="outline"
          color="status.danger"
          flexShrink={0}
          loading={busy}
          disabled={!incarnation.trim()}
        >
          {m.environments_purgeEarlier()}
        </Button>
      </styled.form>
    </VStack>
  );
}

/** One environment of the list, with its badges and the buttons that act on it. */
export function EnvironmentRow({
  environment,
  onAccess,
  onRename,
  onDelete,
}: {
  environment: EnvInfo;
  onAccess: (trigger: HTMLElement) => void;
  onRename: (trigger: HTMLElement) => void;
  onDelete: (trigger: HTMLElement) => void;
}) {
  return (
    <HStack
      data-testid="environment-row"
      data-environment={environment.name}
      aria-current={environment.current ? "true" : undefined}
      justify="space-between"
      gap="3"
      px="4"
      py="3"
      borderBottomWidth="1px"
      borderColor="border.default"
      _last={{ borderBottomWidth: "0" }}
    >
      <HStack gap="2" minW="0">
        <Layers3 size={15} aria-hidden="true" />
        <Text fontWeight="semibold" truncate>
          {environment.name}
        </Text>
        {environment.current && <Badge size="sm">{m.environments_current()}</Badge>}
        {environment.restricted && (
          <Badge size="sm">
            <Lock size={12} aria-hidden="true" />
            {m.environments_restricted()}
          </Badge>
        )}
      </HStack>
      <HStack gap="1">
        <Button
          size="sm"
          variant="ghost"
          aria-label={`${m.access_open()}: ${environment.name}`}
          onClick={(event) => onAccess(event.currentTarget)}
        >
          <Users size={14} aria-hidden="true" />
          {m.access_open()}
        </Button>
        <Button
          size="sm"
          variant="ghost"
          aria-label={`${m.environments_rename()}: ${environment.name}`}
          onClick={(event) => onRename(event.currentTarget)}
        >
          <Pencil size={14} aria-hidden="true" />
          {m.environments_rename()}
        </Button>
        <Button
          size="sm"
          variant="ghost"
          color="status.danger"
          disabled={environment.current}
          title={environment.current ? m.environments_currentCannotBeDeleted() : undefined}
          aria-label={`${m.environments_delete()}: ${environment.name}`}
          onClick={(event) => onDelete(event.currentTarget)}
        >
          <Trash2 size={14} aria-hidden="true" />
          {m.environments_delete()}
        </Button>
      </HStack>
    </HStack>
  );
}

/** Whether deleting an environment also deletes its stored revisions. */
export function PurgeCheckbox({
  checked,
  disabled,
  onChange,
}: {
  checked: boolean;
  disabled: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <HStack mt="4" gap="2" alignItems="start">
      <input
        id="purge-environment"
        type="checkbox"
        checked={checked}
        disabled={disabled}
        onChange={(event) => onChange(event.target.checked)}
      />
      <styled.label htmlFor="purge-environment" fontSize="sm">
        {m.environments_purge()}
      </styled.label>
    </HStack>
  );
}
