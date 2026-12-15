import { useId, useState } from "react";
import { Flex, VStack, styled } from "styled-system/jsx";
import { ErrorAlert } from "../../components/error-alert";
import { ModalDialog } from "../../components/modal-dialog";
import { Button, Heading, Input, Text, Textarea } from "../../components/ui";
import type { ArtifactRow, DotenvEntry, DotenvSnapshot } from "../../lib/types";
import { m } from "../../paraglide/messages";
import { useDotenvEditor, type DraftEntry } from "./use-dotenv-editor";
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
  return (
    <>
      <Button variant="outline" disabled={disabled} onClick={() => setOpen(true)}>
        {m.dotenv_edit()}
      </Button>
      {open && (
        <DotenvEditor
          row={row}
          load={view.readDotenv}
          save={view.saveDotenv}
          onClose={() => setOpen(false)}
        />
      )}
    </>
  );
}

function DotenvEditor({
  row,
  load,
  save,
  onClose,
}: {
  row: ArtifactRow;
  load: (row: ArtifactRow) => Promise<DotenvSnapshot>;
  save: (row: ArtifactRow, revision: string, entries: DotenvEntry[]) => Promise<void>;
  onClose: () => void;
}) {
  const title = useId();
  const desc = useId();
  const state = useDotenvEditor(row, load, save, onClose);
  const [confirm, setConfirm] = useState(false);
  return (
    <ModalDialog
      labelledBy={title}
      describedBy={desc}
      dismissible={!state.dirty && !state.saving}
      wide
      onClose={onClose}
    >
      <VStack alignItems="stretch" gap="3">
        <Heading as="h2" id={title}>
          {m.dotenv_edit()}
        </Heading>
        <Text>{row.path}</Text>
        <Text id={desc}>{m.dotenv_saveHelp()}</Text>
        {state.error && <ErrorAlert error={state.error} />}
        {state.loading && <Text role="status">{m.common_loading()}</Text>}
        {!state.loaded && state.error && (
          <Button onClick={() => void state.reload()}>{m.common_retry()}</Button>
        )}
        {!state.loaded && (
          <Button variant="outline" onClick={onClose}>
            {m.artifact_cancel()}
          </Button>
        )}
        {state.loaded && (
          <form
            onSubmit={(event) => {
              event.preventDefault();
              if (!confirm && state.canSave) void state.save();
            }}
          >
            <VStack alignItems="stretch" gap="3">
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
                  <Button onClick={onClose}>{m.dotenv_discard()}</Button>
                </Flex>
              ) : (
                <Flex gap="2" flexWrap="wrap">
                  <Button
                    variant="outline"
                    disabled={state.busy}
                    onClick={() => {
                      if (state.dirty) setConfirm(true);
                      else onClose();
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
  onEdit: (change: Partial<DotenvEntry>) => void;
  onRemove: () => void;
}) {
  const [visible, setVisible] = useState(!item.key);
  const keyId = useId();
  const valueId = useId();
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
          <Textarea
            id={valueId}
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
