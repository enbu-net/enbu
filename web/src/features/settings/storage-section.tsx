import { useId, useState } from "react";
import { VStack, styled } from "styled-system/jsx";
import { Button, Input, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { useSession } from "../../lib/session";
import { m } from "../../paraglide/messages";
import { Section } from "./section";

export function StorageSection() {
  const { repo, reloadRepo } = useSession();
  if (!repo?.initialized || !repo.storage) return null;
  return <WorkspaceStorage key={repo.path} current={repo.storage} onChanged={reloadRepo} />;
}

function WorkspaceStorage({
  current,
  onChanged,
}: {
  current: string;
  onChanged: () => Promise<void>;
}) {
  const id = useId();
  const [storage, setStorage] = useState(current);
  const [original, setOriginal] = useState(current);
  const [paused, setPaused] = useState(false);
  const [saving, setSaving] = useState(false);
  const [done, setDone] = useState(false);
  const [error, setError] = useState<DisplayError | null>(null);
  async function migrate(event: React.FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!paused) return;
    setSaving(true);
    setError(null);
    setDone(false);
    try {
      const next = storage.trim();
      await backend.ChangeStorage(next);
      setOriginal(next);
      setStorage(next);
      setPaused(false);
      setDone(true);
      await onChanged();
    } catch (err) {
      setError(toDisplayError(err));
    } finally {
      setSaving(false);
    }
  }
  return (
    <Section title={m.storage_title()}>
      <Text fontSize="sm" color="fg.muted">
        {m.storage_description()}
      </Text>
      {error && <ErrorAlert error={error} onDismiss={() => setError(null)} />}
      {done && <Text role="status">{m.storage_done()}</Text>}
      <styled.form onSubmit={(event) => void migrate(event)}>
          <VStack alignItems="stretch" gap="3">
            <styled.label htmlFor={id}>{m.init_storage()}</styled.label>
            <Input
              id={id}
              value={storage}
              disabled={saving}
              onChange={(event) => {
                setStorage(event.target.value);
                setDone(false);
              }}
            />
            <Text fontSize="sm" color="fg.muted">
              {m.init_storageOptions()}
            </Text>
            <label>
              <input
                type="checkbox"
                checked={paused}
                disabled={saving}
                onChange={(event) => setPaused(event.target.checked)}
              />{" "}
              {m.storage_writesPaused()}
            </label>
            <Button
              type="submit"
              loading={saving}
              disabled={
                !paused || !storage.trim() || storage.trim() === original
              }
            >
              {m.storage_migrate()}
            </Button>
          </VStack>
        </styled.form>
    </Section>
  );
}
