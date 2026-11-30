import { useCallback, useEffect, useId, useRef, useState } from "react";
import { History, KeyRound, RotateCcw } from "lucide-react";
import { Box, HStack, VStack, styled } from "styled-system/jsx";
import { Badge, Button, Spinner, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { Notice } from "../../components/notice";
import { SectionHeader } from "../../components/layout";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type {
  Diff,
  EnvironmentTarget,
  ExposedDevice,
  ExposedValue,
  HistoryEntry,
} from "../../lib/types";
import type { Workspace } from "../dashboard/use-workspace";
import { m } from "../../paraglide/messages";
import { getLocale } from "../../paraglide/runtime";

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

  const newestFirst = [...(entries ?? [])].reverse();
  const formatTime = (timestamp: string) => new Date(timestamp).toLocaleString(getLocale());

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
            {newestFirst.map((entry) => {
              const latest = entry.index === entries.length;
              return (
                <HStack
                  key={entry.tag}
                  data-testid="history-revision"
                  justify="space-between"
                  gap="3"
                  px="4"
                  py="3"
                  borderBottomWidth="1px"
                  borderColor="border.default"
                  _last={{ borderBottomWidth: "0" }}
                >
                  <HStack gap="2" minW="0">
                    <History size={15} aria-hidden="true" />
                    <Text fontWeight="semibold">
                      {m.history_revision({ index: String(entry.index) })}
                    </Text>
                    <Text fontSize="sm" color="fg.muted">
                      {formatTime(entry.timestamp)}
                    </Text>
                    {latest && <Badge size="sm">{m.history_latest()}</Badge>}
                  </HStack>
                  {!latest && (
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={busy}
                      aria-label={`${m.history_restore()}: ${m.history_revision({ index: String(entry.index) })}`}
                      onClick={() =>
                        void run(async () => {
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
                        })
                      }
                    >
                      <RotateCcw size={14} aria-hidden="true" />
                      {m.history_restore()}
                    </Button>
                  )}
                </HStack>
              );
            })}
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

/**
 * The values a device that lost access could read, which `enbu history
 * exposed` lists. Working them out reads the whole history, so it waits for
 * the button.
 */
function ExposedSection({ env }: { env: string }) {
  const [values, setValues] = useState<ExposedValue[] | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<DisplayError | null>(null);
  const titleId = useId();

  async function check() {
    setBusy(true);
    setError(null);
    try {
      setValues(await backend.ExposedValues(env));
    } catch (err) {
      setError(toDisplayError(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <styled.section aria-labelledby={titleId} mt="6">
      <VStack alignItems="stretch" gap="2">
        <HStack justify="space-between" gap="3">
          <HStack gap="2" minW="0">
            <KeyRound size={15} aria-hidden="true" />
            <Text id={titleId} fontWeight="semibold">
              {m.history_exposedTitle()}
            </Text>
          </HStack>
          <Button size="sm" variant="outline" loading={busy} onClick={() => void check()}>
            {m.history_exposedCheck()}
          </Button>
        </HStack>
        <Text fontSize="sm" color="fg.muted">
          {m.history_exposedDescription()}
        </Text>
        {error && <ErrorAlert error={error} onDismiss={() => setError(null)} />}
        {values !== null &&
          (values.length === 0 ? (
            <Text fontSize="sm" data-testid="exposed-none">
              {m.history_exposedNone()}
            </Text>
          ) : (
            <>
              <Text fontSize="sm">{m.history_exposedFound()}</Text>
              <styled.ul
                data-testid="exposed-values"
                listStyle="none"
                p="3"
                bg="bg.muted"
                borderRadius="lg"
                fontSize="sm"
              >
                {values.map((value) => (
                  <styled.li key={`${value.file}\u0000${value.variable ?? ""}`} py="1">
                    <styled.span fontFamily="mono">
                      {value.variable ? `${value.file}  ${value.variable}` : value.file}
                    </styled.span>{" "}
                    <styled.span color="fg.muted">
                      {value.devices.map(deviceLabel).join(", ")}
                    </styled.span>
                  </styled.li>
                ))}
              </styled.ul>
            </>
          ))}
      </VStack>
    </styled.section>
  );
}

function deviceLabel(device: ExposedDevice) {
  const name = device.name ? `${device.name} ${device.fingerprint}` : device.fingerprint;
  return device.member ? m.history_exposedNoAccess({ name }) : m.history_exposedRemoved({ name });
}

function RevisionSelect({
  id,
  entries,
  value,
  onChange,
}: {
  id: string;
  entries: HistoryEntry[];
  value: number;
  onChange: (index: number) => void;
}) {
  return (
    <styled.select
      id={id}
      value={value}
      {...selectStyles}
      onChange={(event) => onChange(Number(event.target.value))}
    >
      {entries.map((entry) => (
        <option key={entry.tag} value={entry.index}>
          {m.history_revision({ index: String(entry.index) })}
        </option>
      ))}
    </styled.select>
  );
}

function DiffView({ diff }: { diff: Diff }) {
  const groups = [
    { sign: "+", label: m.history_added(), keys: diff.added, color: "status.success" },
    { sign: "-", label: m.history_removed(), keys: diff.removed, color: "status.danger" },
    { sign: "~", label: m.history_modified(), keys: diff.modified, color: "fg.default" },
  ].filter((group) => group.keys.length > 0);
  if (groups.length === 0) {
    return <Text color="fg.muted">{m.history_noDifferences()}</Text>;
  }
  return (
    <VStack
      alignItems="stretch"
      gap="1"
      p="3"
      bg="bg.muted"
      borderRadius="lg"
      fontFamily="mono"
      fontSize="sm"
    >
      {groups.flatMap((group) =>
        group.keys.map((key) => (
          <Text key={`${group.sign}${key}`} color={group.color} title={group.label}>
            {group.sign} {key}
          </Text>
        )),
      )}
    </VStack>
  );
}

const selectStyles = {
  h: "32px",
  px: "2",
  color: "fg.default",
  bg: "bg.muted",
  borderWidth: "1px",
  borderColor: "border.default",
  borderRadius: "md",
  fontSize: "sm",
  // A native select is as wide as its longest option, which may be a
  // 100-character environment name.
  minW: "0",
  maxW: "full",
} as const;
