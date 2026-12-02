import { useId, useState } from "react";
import { Box, HStack, VStack, styled } from "styled-system/jsx";
import { Button, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { Notice } from "../../components/notice";
import { SectionHeader } from "../../components/layout";
import type { EnvironmentTarget } from "../../lib/types";
import { resolveWorkspaceEnvironment, type Workspace } from "../dashboard/use-workspace";
import { useHistory } from "./use-history";
import { revisionRange, type RevisionRange } from "./revision-range";
import { List, LoadingStatus } from "../../components/list";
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
  const env = resolveWorkspaceEnvironment(picked, workspace.environments);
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
  const history = useHistory(repoPath, target, refresh);
  const { entries, diff, restored, busy, error, restore } = history;
  const [range, setRange] = useState<RevisionRange | null>(null);
  const { from, to } = revisionRange(entries?.length ?? 0, range);

  const newestFirst = [...(entries ?? [])].reverse();

  return (
    <>
      {error && (
        <Box mb="4">
          <ErrorAlert error={error} onDismiss={history.dismiss} />
        </Box>
      )}
      {restored !== null && (
        <Notice onDismiss={history.dismissRestored}>
          {m.history_restored({ index: String(restored) })}
        </Notice>
      )}
      {entries === null ? (
        !error && <LoadingStatus />
      ) : entries.length === 0 ? (
        <Text color="fg.muted" textAlign="center" py="8">
          {m.history_empty()}
        </Text>
      ) : (
        <VStack alignItems="stretch" gap="5">
          <List>
            {newestFirst.map((entry) => (
              <RevisionRow
                key={entry.tag}
                entry={entry}
                latest={entry.index === entries.length}
                busy={busy}
                onRestore={() => void restore(entry)}
              />
            ))}
          </List>
          {entries.length > 1 && (
            <VStack alignItems="stretch" gap="3">
              <HStack gap="2" flexWrap="wrap">
                <styled.label htmlFor={fromId} fontSize="sm" color="fg.muted">
                  {m.history_from()}
                </styled.label>
                <RevisionSelect
                  id={fromId}
                  entries={newestFirst}
                  value={from}
                  onChange={(value) => setRange({ length: entries.length, from: value, to })}
                />
                <styled.label htmlFor={toId} fontSize="sm" color="fg.muted">
                  {m.history_to()}
                </styled.label>
                <RevisionSelect
                  id={toId}
                  entries={newestFirst}
                  value={to}
                  onChange={(value) => setRange({ length: entries.length, from, to: value })}
                />
                <Button
                  size="sm"
                  variant="outline"
                  loading={busy}
                  onClick={() => void history.compare(from, to)}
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
