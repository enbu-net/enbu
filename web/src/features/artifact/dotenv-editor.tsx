import { useId, useState } from "react";
import { Flex, VStack, styled } from "styled-system/jsx";
import { ErrorAlert } from "../../components/error-alert";
import { ModalDialog } from "../../components/modal-dialog";
import { Button, Heading, Input, Text, Textarea } from "../../components/ui";
import type { ArtifactRow, DotenvEntry, DotenvSaveResult, DotenvSnapshot } from "../../lib/types";
import type { DisplayError } from "../../lib/app-error";
import { useHost } from "../../lib/use-host";
import { m } from "../../paraglide/messages";
import type { DraftEntry } from "./dotenv-draft";
import { DotenvReview } from "./dotenv-review";
import { useDotenvEditor, useDotenvGuard } from "./use-dotenv-editor";
import type { ArtifactsView } from "./use-artifacts";

export function EditDotenv({
  row,
  view,
  disabled,
}: {
  row: ArtifactRow;
  view: ArtifactsView;
  disabled: boolean;
}) {
  const [open, setOpen] = useState(false);
  const guard = useDotenvGuard(setOpen);
  return (
    <>
      {!open && guard.error && <ErrorAlert error={guard.error} />}
      <Button
        variant="outline"
        disabled={disabled || guard.busy}
        onClick={() => void guard.toggle(true)}
      >
        {m.dotenv_edit()}
      </Button>
      {open && (
        <DotenvEditor
          row={row}
          scope={view.dotenvScope}
          load={view.readDotenv}
          save={view.saveDotenv}
          guard={guard}
        />
      )}
    </>
  );
}

function DotenvEditor({
  row,
  scope,
  load,
  save,
  guard,
}: {
  row: ArtifactRow;
  scope: string;
  load: (row: ArtifactRow) => Promise<DotenvSnapshot>;
  save: (row: ArtifactRow, revision: string, entries: DotenvEntry[]) => Promise<DotenvSaveResult>;
  guard: ReturnType<typeof useDotenvGuard>;
}) {
  const title = useId();
  const desc = useId();
  const host = useHost();
  const state = useDotenvEditor(row, scope, load, save, () => void guard.toggle(false));
  const error = state.error ?? guard.error;
  const close = () => (guard.busy ? undefined : void state.close());
  const [confirm, setConfirm] = useState(false);
  const [reviewing, setReviewing] = useState(false);
  return (
    <ModalDialog
      labelledBy={title}
      describedBy={desc}
      dismissible={!state.dirty && !state.saving}
      deferDismiss
      wide
      onClose={close}
    >
      <VStack alignItems="stretch" gap="3">
        <Heading as="h2" id={title}>
          {m.dotenv_edit()}
        </Heading>
        <Text>{row.path}</Text>
        <Text id={desc}>{m.dotenv_saveHelp()}</Text>
        {error && <DotenvErrorNotice error={error} />}
        {state.saved === undefined && <DraftNotice host={host} state={state} />}
        {state.saved !== undefined && (
          <SavedNotice
            result={state.saved}
            busy={state.saving}
            closing={guard.busy}
            close={close}
          />
        )}
        {state.loading && <Text role="status">{m.common_loading()}</Text>}
        {state.canRetry && (
          <Button disabled={state.loading} onClick={() => void state.reload()}>
            {m.common_retry()}
          </Button>
        )}
        {!state.loaded && (
          <Button variant="outline" onClick={close}>
            {m.artifact_cancel()}
          </Button>
        )}
        {reviewing && state.review && (
          <DotenvReview
            {...state.review}
            onBack={() => setReviewing(false)}
            onResolve={(entries) => {
              state.resolve(entries);
              setReviewing(false);
            }}
          />
        )}
        {state.loaded && state.saved === undefined && !reviewing && (
          <form
            onSubmit={(event) => {
              event.preventDefault();
              if (!confirm && state.canSave) void state.save();
            }}
          >
            <VStack alignItems="stretch" gap="3">
              {state.changed &&
                !confirm &&
                (state.review ? (
                  <Button onClick={() => setReviewing(true)}>{m.dotenv_compare()}</Button>
                ) : (
                  <Text role="alert">{m.error_dotenv_invalid()}</Text>
                ))}
              {state.entries.map((item, index) => (
                <EditVariable
                  key={item.id}
                  item={item}
                  index={index}
                  disabled={state.busy || confirm}
                  onEdit={(change) => state.edit(item.id, change)}
                  onRemove={() => state.remove(item.id)}
                />
              ))}
              <Button variant="outline" disabled={state.busy || confirm} onClick={state.add}>
                {m.dotenv_add()}
              </Button>
              {state.dirty && <Text role="status">{m.dotenv_unsaved()}</Text>}
              {confirm ? (
                <Flex gap="2" flexWrap="wrap">
                  <Button variant="outline" onClick={() => setConfirm(false)}>
                    {m.dotenv_keepEditing()}
                  </Button>
                  <Button onClick={close}>{m.dotenv_discard()}</Button>
                </Flex>
              ) : (
                <Flex gap="2" flexWrap="wrap">
                  <Button
                    variant="outline"
                    disabled={state.busy}
                    onClick={() => {
                      if (state.dirty) setConfirm(true);
                      else close();
                    }}
                  >
                    {m.artifact_cancel()}
                  </Button>
                  <Button type="submit" loading={state.busy} disabled={!state.canSave}>
                    {m.dotenv_save()}
                  </Button>
                </Flex>
              )}
            </VStack>
          </form>
        )}
      </VStack>
    </ModalDialog>
  );
}

function SavedNotice({
  result,
  busy,
  closing,
  close,
}: {
  result: DotenvSaveResult;
  busy: boolean;
  closing: boolean;
  close: () => void;
}) {
  return (
    <>
      <Text role="status">
        {result.path ? m.dotenv_copyWritten({ path: result.path }) : m.dotenv_noChanges()}
      </Text>
      {result.temporary && (
        <Text role="alert">{m.dotenv_cleanupRequired({ path: result.temporary })}</Text>
      )}
      <Button onClick={close} disabled={busy || closing}>
        {m.dotenv_done()}
      </Button>
    </>
  );
}

function DotenvErrorNotice({ error }: { error: DisplayError }) {
  if (error.code === "unavailable" && error.params.draftAccess === "retry") {
    return <Text role="alert">{m.dotenv_draftAccessUnavailable()}</Text>;
  }
  return <ErrorAlert error={error} />;
}

function DraftNotice({
  host,
  state,
}: {
  host: ReturnType<typeof useHost>;
  state: ReturnType<typeof useDotenvEditor>;
}) {
  if (host === "desktop")
    return (
      <>
        <Text>{m.dotenv_closeDesktop()}</Text>
        {state.recovered && <Text role="status">{m.dotenv_recoveredDesktop()}</Text>}
        {state.dirty && state.status === "unavailable" && (
          <Text role="status">{m.dotenv_unavailableDesktop()}</Text>
        )}
      </>
    );
  if (host !== "vscode") return null;
  return (
    <>
      <Text>{m.dotenv_closeVSCode()}</Text>
      {state.recovered && <Text role="status">{m.dotenv_draftRecovered()}</Text>}
      {state.dirty && state.status === "pending" && (
        <Text role="status">{m.dotenv_draftPending()}</Text>
      )}
      {state.dirty && state.status === "unavailable" && (
        <>
          <Text role="status">{m.dotenv_draftUnavailable()}</Text>
          <Button variant="outline" disabled={state.busy} onClick={() => void state.retryRetain()}>
            {m.dotenv_retryRetain()}
          </Button>
        </>
      )}
      {state.dirty && state.status === "retained" && (
        <Text role="status">{m.dotenv_draftRetained()}</Text>
      )}
    </>
  );
}

function EditVariable({
  item,
  index,
  disabled,
  onEdit,
  onRemove,
}: {
  item: DraftEntry;
  index: number;
  disabled: boolean;
  onEdit: (change: Partial<DraftEntry>) => void;
  onRemove: () => void;
}) {
  const [visible, setVisible] = useState(!item.key);
  const keyId = useId();
  const valueId = useId();
  const exactHint = useId();
  const number = index + 1;
  return (
    <VStack alignItems="stretch" gap="2">
      <styled.label htmlFor={keyId}>{m.dotenv_key({ number })}</styled.label>
      <Input
        id={keyId}
        value={item.key}
        disabled={disabled}
        autoComplete="off"
        spellCheck={false}
        onChange={(event) => onEdit({ key: event.target.value })}
      />
      {visible && (
        <>
          <styled.label htmlFor={valueId}>{m.dotenv_value({ number })}</styled.label>
          {item.exact && <Text id={exactHint}>{m.dotenv_exactHelp()}</Text>}
          <Textarea
            id={valueId}
            aria-describedby={item.exact ? exactHint : undefined}
            value={item.value}
            disabled={disabled}
            autoComplete="off"
            spellCheck={false}
            rows={2}
            onChange={(event) => onEdit({ value: event.target.value })}
          />
        </>
      )}
      <Flex gap="2" flexWrap="wrap">
        <Button variant="outline" disabled={disabled} onClick={() => setVisible((shown) => !shown)}>
          {visible ? m.dotenv_hideValue({ number }) : m.dotenv_showValue({ number })}
        </Button>
        <Button variant="outline" disabled={disabled} onClick={onRemove}>
          {m.dotenv_remove({ number })}
        </Button>
      </Flex>
    </VStack>
  );
}
