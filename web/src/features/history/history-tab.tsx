import { useCallback, useEffect, useId, useRef, useState } from "react";
import { Box, HStack, VStack, styled } from "styled-system/jsx";
import { Button, Spinner, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { Notice } from "../../components/notice";
import { SectionHeader } from "../../components/layout";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type { Diff, EnvironmentTarget, HistoryEntry } from "../../lib/types";
import type { Workspace } from "../dashboard/use-workspace";
import { m } from "../../paraglide/messages";
import { ExposedSection } from "./exposed-section";
import { RevisionRow, RevisionSelect, DiffView, selectStyles } from "./revision-parts";

/**
 * The revisions that changed an environment's secrets, with the comparison
 * and restore of `enbu history diff` and `enbu history restore`.
 */
export function HistoryTab({ repoPath, workspace }: { repoPath: string; workspace: Workspace }) {
  const envId = useId();
  const [picked, setPicked] = useState("");
  const selected = workspace.environments.find(({ name }) => name === picked);
  const env =
    selected?.name ?? (workspace.currentEnvironment || workspace.environments[0]?.name || "");
  const incarnation = workspace.environments.find(({ name }) => name === env)?.incarnation ?? "";
  return (
    <>
      <SectionHeader title={m.history_title()}>
        <HStack gap="2" minW="0" maxW="full">
          <styled.label htmlFor={envId} fontSize="sm" color="fg.muted">
            {m.history_environment()}
          </styled.label>
          <styled.select
            id={envId}
            value={env}
            title={env}
            {...selectStyles}
            onChange={(event) => {
              setPicked(event.target.value);
            }}
          >
            {workspace.environments.map((environment) => (
              <option key={environment.name} value={environment.name}>
                {environment.name}
              </option>
            ))}
          </styled.select>
        </HStack>
      </SectionHeader>
      {env && (
        <HistoryContent
          key={JSON.stringify([repoPath, workspace.workspaceID, env, incarnation])}
          repoPath={repoPath}
          target={{ workspace_id: workspace.workspaceID, environment: env, incarnation }}
          refresh={workspace.refresh}
        />
      )}
    </>
  );
}

function HistoryContent({
  repoPath,
  target,
  refresh,
}: {
  repoPath: string;
  target: EnvironmentTarget;
  refresh: Workspace["refresh"];
}) {
  const env = target.environment;
  const fromId = useId();
  const toId = useId();
  const [entries, setEntries] = useState<HistoryEntry[] | null>(null);
  const [from, setFrom] = useState(0);
  const [to, setTo] = useState(0);
  const [diff, setDiff] = useState<Diff | null>(null);
  const [busy, setBusy] = useState(false);
  const [restored, setRestored] = useState<number | null>(null);
  const [error, setError] = useState<DisplayError | null>(null);
  const request = useRef(0);
  const mounted = useRef(false);

  const load = useCallback(async (name: string) => {
    // A newer load, for example after picking another environment, wins.
    const id = ++request.current;
    setError(null);
    setDiff(null);
    // Drop the previous list, so its entries cannot be acted on in another environment.
    setEntries(null);
    try {
      const list = await backend.ListHistory(name);
      if (id !== request.current) return;
      setEntries(list);
      setTo(list.length);
      setFrom(Math.max(1, list.length - 1));
    } catch (err) {
      if (id === request.current) setError(toDisplayError(err));
    }
  }, []);

  useEffect(() => {
    mounted.current = true;
    void load(env);
    return () => {
      mounted.current = false;
      request.current++;
    };
  }, [env, load]);

  async function run(action: () => Promise<void>) {
    setBusy(true);
    setError(null);
    try {
      await action();
    } catch (err) {
      setError(toDisplayError(err));
    } finally {
      setBusy(false);
    }
  }

  const restore = (entry: HistoryEntry) =>
    run(async () => {
      try {
        await backend.RestoreHistory(repoPath, target, entry.tag);
      } catch (err) {
        if (mounted.current && toDisplayError(err).code === "conflict") {
          await refresh();
          if (mounted.current) await load(env);
        }
        throw err;
      }
      if (mounted.current) {
        setRestored(entry.index);
        await Promise.all([load(env), refresh()]);
      } else {
        await refresh();
      }
    });

  const newestFirst = [...(entries ?? [])].reverse();

  return (
    <>
      {error && (
        <Box mb="4">
          <ErrorAlert error={error} onDismiss={() => setError(null)} />
        </Box>
      )}
      {restored !== null && (
        <Notice onDismiss={() => setRestored(null)}>
          {m.history_restored({ index: String(restored) })}
        </Notice>
      )}
      {entries === null ? (
        !error && (
          <HStack role="status" py="8" justify="center">
            <Spinner size="sm" aria-hidden="true" />
            <Text color="fg.muted">{m.common_loading()}</Text>
          </HStack>
        )
      ) : entries.length === 0 ? (
        <Text color="fg.muted" textAlign="center" py="8">
          {m.history_empty()}
        </Text>
      ) : (
        <VStack alignItems="stretch" gap="5">
          <Box overflow="hidden" borderWidth="1px" borderColor="border.default" borderRadius="xl">
            {newestFirst.map((entry) => (
              <RevisionRow
                key={entry.tag}
                entry={entry}
                latest={entry.index === entries.length}
                busy={busy}
                onRestore={() => void restore(entry)}
              />
            ))}
          </Box>
          {entries.length > 1 && (
            <VStack alignItems="stretch" gap="3">
              <HStack gap="2" flexWrap="wrap">
                <styled.label htmlFor={fromId} fontSize="sm" color="fg.muted">
                  {m.history_from()}
                </styled.label>
                <RevisionSelect id={fromId} entries={newestFirst} value={from} onChange={setFrom} />
                <styled.label htmlFor={toId} fontSize="sm" color="fg.muted">
                  {m.history_to()}
                </styled.label>
                <RevisionSelect id={toId} entries={newestFirst} value={to} onChange={setTo} />
                <Button
                  size="sm"
                  variant="outline"
                  loading={busy}
                  onClick={() =>
                    void run(async () => setDiff(await backend.DiffHistory(env, from, to)))
                  }
                >
                  {m.history_compare()}
                </Button>
              </HStack>
              {diff && <DiffView diff={diff} />}
            </VStack>
          )}
        </VStack>
      )}
      <ExposedSection env={env} />
    </>
  );
}
