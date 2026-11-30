import { useEffect, useId, useState, type RefObject } from "react";
import { HStack, VStack, styled } from "styled-system/jsx";
import { Button, Heading, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { ModalDialog } from "../../components/modal-dialog";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type { EnvInfo, MemberInfo } from "../../lib/types";
import { m } from "../../paraglide/messages";

/** What a member may do with one environment, as the default policy's roles give it. */
type Level = "none" | "viewer" | "editor";

const resourcePrefix = "secrets/";

/** The resource an environment's roles name. */
export function environmentResource(env: EnvInfo): string {
  return resourcePrefix + (env.incarnation || env.name);
}

function levelOf(member: MemberInfo, resource: string): Level {
  const roles = member.roles.filter((r) => r.env === resource).map((r) => r.role);
  if (roles.includes("editor")) return "editor";
  if (roles.includes("viewer")) return "viewer";
  return "none";
}

/**
 * Who can see one environment: every member, or only the members chosen
 * here (`enbu switch --restrict` and `enbu member role viewer|editor --env`).
 * The workspace policy decides who may change it; a refusal shows as an error.
 */
export function AccessDialog({
  environment,
  triggerRef,
  onChanged,
  onClose,
}: {
  environment: EnvInfo;
  triggerRef?: RefObject<HTMLElement | null>;
  onChanged: () => Promise<void>;
  onClose: () => void;
}) {
  const titleId = useId();
  const descriptionId = useId();
  const resource = environmentResource(environment);
  const [members, setMembers] = useState<MemberInfo[]>([]);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<DisplayError | null>(null);

  async function load() {
    try {
      setMembers(await backend.ListMembers());
    } catch (err) {
      setError(toDisplayError(err));
    }
  }

  useEffect(() => {
    let live = true;
    backend.ListMembers().then(
      (list) => {
        if (live) setMembers(list);
      },
      (err: unknown) => {
        if (live) setError(toDisplayError(err));
      },
    );
    return () => {
      live = false;
    };
  }, []);

  async function run(action: () => Promise<void>) {
    setBusy(true);
    setError(null);
    try {
      await action();
      await onChanged();
      await load();
    } catch (err) {
      setError(toDisplayError(err));
    } finally {
      setBusy(false);
    }
  }

  async function setLevel(member: MemberInfo, level: Level) {
    const current = levelOf(member, resource);
    if (current === level) return;
    await run(async () => {
      if (current !== "none") {
        await backend.SetRole(member.device_id, current, environment.name, false);
      }
      if (level !== "none") {
        await backend.SetRole(member.device_id, level, environment.name, true);
      }
    });
  }

  const restricted = environment.restricted;
  return (
    <ModalDialog
      labelledBy={titleId}
      describedBy={descriptionId}
      dismissible={!busy}
      returnFocusRef={triggerRef}
      wide
      onClose={onClose}
    >
      <Heading id={titleId} size="lg" fontWeight="extrabold">
        {m.access_title({ name: environment.name })}
      </Heading>
      <Text id={descriptionId} fontSize="sm" color="fg.muted" mt="2">
        {m.access_description()}
      </Text>
      {error && (
        <styled.div mt="3">
          <ErrorAlert error={error} onDismiss={() => setError(null)} />
        </styled.div>
      )}
      <styled.fieldset mt="4" disabled={busy}>
        <styled.legend fontWeight="semibold" fontSize="sm" mb="2">
          {m.access_who()}
        </styled.legend>
        <VStack alignItems="stretch" gap="2">
          {(
            [
              [false, m.access_everyone()],
              [true, m.access_chosen()],
            ] as const
          ).map(([value, label]) => (
            <styled.label key={String(value)} display="flex" alignItems="center" gap="2">
              <input
                type="radio"
                name="access-scope"
                checked={restricted === value}
                onChange={() =>
                  void run(() => backend.RestrictEnvironment(environment.name, value))
                }
              />
              <Text fontSize="sm">{label}</Text>
            </styled.label>
          ))}
        </VStack>
      </styled.fieldset>
      {restricted && (
        <VStack alignItems="stretch" gap="2" mt="4" data-testid="access-members">
          {members.map((member) => {
            const selectId = `access-${member.device_id}`;
            return (
              <HStack key={member.device_id} justify="space-between" gap="3">
                <styled.label htmlFor={selectId} fontSize="sm" truncate>
                  {member.name || member.fingerprint}
                  {member.self ? ` ${m.access_you()}` : ""}
                </styled.label>
                <styled.select
                  id={selectId}
                  value={levelOf(member, resource)}
                  disabled={busy}
                  onChange={(event) => void setLevel(member, event.target.value as Level)}
                  h="32px"
                  px="2"
                  color="fg.default"
                  bg="bg.muted"
                  borderWidth="1px"
                  borderColor="border.default"
                  borderRadius="md"
                  fontSize="sm"
                >
                  <option value="none">{m.access_none()}</option>
                  <option value="viewer">{m.access_viewer()}</option>
                  <option value="editor">{m.access_editor()}</option>
                </styled.select>
              </HStack>
            );
          })}
        </VStack>
      )}
      <HStack justify="end" mt="6">
        <Button variant="outline" disabled={busy} onClick={onClose}>
          {m.access_done()}
        </Button>
      </HStack>
    </ModalDialog>
  );
}
