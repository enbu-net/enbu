import { useId, useState } from "react";
import { VStack, styled } from "styled-system/jsx";
import { Button, Input, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { useSession } from "../../lib/session";
import { m } from "../../paraglide/messages";
import { Section } from "./section";
import { useControlUsage } from "../../lib/use-control-usage";
import { RefoundSection } from "./refound-section";
import { useStorageMigration } from "./use-settings-backend";

export function StorageSection() {
  const { repo } = useSession();
  const storage = repo?.initialized ? (repo.storage ?? "") : "";
  const usage = useControlUsage(repo && storage ? `${repo.path}:${storage}` : null);
  if (!repo || !storage) return null;
  return (
    <>
      <WorkspaceStorage key={repo.path} current={storage} />
      <RefoundSection key={`refound:${repo.path}`} usage={usage} />
    </>
  );
}

function WorkspaceStorage({ current }: { current: string }) {
  const id = useId();
  const [storage, setStorage] = useState(current);
  const [original, setOriginal] = useState(current);
  // The workspace can move from elsewhere (founded again, or followed on
  // another screen): take its new storage, keeping a status already shown.
  const [seen, setSeen] = useState(current);
  if (seen !== current) {
    setSeen(current);
    setStorage(current);
    setOriginal(current);
  }
  const [paused, setPaused] = useState(false);
  const [done, setDone] = useState(false);
  const { busy: saving, error, setError, migrate: move } = useStorageMigration();
  async function migrate(event: React.SubmitEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!paused) return;
    setDone(false);
    const next = storage.trim();
    if (!(await move(next))) return;
    setOriginal(next);
    setStorage(next);
    setPaused(false);
    setDone(true);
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
            disabled={!paused || !storage.trim() || storage.trim() === original}
          >
            {m.storage_migrate()}
          </Button>
        </VStack>
      </styled.form>
    </Section>
  );
}
