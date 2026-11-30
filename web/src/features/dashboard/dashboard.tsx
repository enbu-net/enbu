import { useState, type ReactNode } from "react";
import { History, KeyRound, Layers3, SlidersHorizontal, Users } from "lucide-react";
import { SiGithub } from "@icons-pack/react-simple-icons";
import { Box, Flex, styled } from "styled-system/jsx";
import { Heading, Tabs } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { openURL } from "../../lib/platform";
import { folderName } from "../../lib/paths";
import type { RepoInfo } from "../../lib/types";
import { EnvironmentsTab } from "../environments/environments-tab";
import { HistoryTab } from "../history/history-tab";
import { MembersTab } from "../members/members-tab";
import { SecretsTab } from "../secrets/secrets-tab";
import { ConfigPanel } from "../config/config-panel";
import { DashboardTab, DashboardTabContent } from "./dashboard-tabs";
import { m } from "../../paraglide/messages";
import { useTransfer, type RunTransfer } from "./use-transfer";
import { useWorkspace, type Workspace } from "./use-workspace";
import { PendingApproval } from "./pending-approval";
import { JoinRequestsBanner, usePendingJoinRequests } from "./join-requests-banner";

type TabContext = {
  repo: RepoInfo;
  workspace: Workspace;
  transfer: RunTransfer;
  recoveryTargets: string;
  rememberRecovery: (targets: string) => void;
  clearRecovery: (target: string) => void;
};

/** A dashboard tab. A new tab is one more entry in tabs. */
type DashboardTabDefinition = {
  value: string;
  label: () => string;
  icon: ReactNode;
  render: (context: TabContext) => ReactNode;
};

const tabs: DashboardTabDefinition[] = [
  {
    value: "secrets",
    label: m.dashboard_secrets,
    icon: <KeyRound size={16} />,
    render: ({ repo, workspace, transfer }) => (
      <SecretsTab repo={repo} workspace={workspace} transfer={transfer} />
    ),
  },
  {
    value: "environments",
    label: m.dashboard_environments,
    icon: <Layers3 size={16} />,
    render: ({ workspace }) => <EnvironmentsTab workspace={workspace} />,
  },
  {
    value: "history",
    label: m.history_title,
    icon: <History size={16} />,
    render: ({ repo, workspace }) => (
      <HistoryTab repoPath={repo.path ?? ""} workspace={workspace} />
    ),
  },
  {
    value: "members",
    label: m.members_title,
    icon: <Users size={16} />,
    render: ({ repo, workspace, transfer, recoveryTargets, rememberRecovery, clearRecovery }) => (
      <MembersTab
        repoPath={repo.path ?? ""}
        environment={workspace.currentEnvironment}
        transfer={transfer}
        recoveryTargets={recoveryTargets}
        rememberRecovery={rememberRecovery}
        clearRecovery={clearRecovery}
      />
    ),
  },
  {
    value: "settings",
    label: m.config_workspace,
    icon: <SlidersHorizontal size={16} />,
    render: ({ workspace }) => <ConfigPanel environments={workspace.environments} />,
  },
];

/** The secrets, environments, history, members and settings of a repository enbu manages. */
export function Dashboard({ repo }: { repo: RepoInfo }) {
  const workspace = useWorkspace(repo.path ?? "");
  const transfer = useTransfer();
  const [recovery, setRecovery] = useState<string[]>([]);
  const [tab, setTab] = useState(tabs[0].value);
  // Once this device is told it is not a member yet, it stays on the waiting
  // screen until a check succeeds: a check that fails for another reason, such
  // as the network, shows its error there and the device keeps asking.
  const [waitingAs, setWaitingAs] = useState<string | null>(null);
  if (workspace.error?.code === "not_member") {
    const fingerprint = workspace.error.params.fingerprint ?? "";
    if (waitingAs !== fingerprint) setWaitingAs(fingerprint);
  } else if (!workspace.error && !workspace.loading && waitingAs !== null) {
    setWaitingAs(null);
  }
  const pending = waitingAs !== null;
  const joinRequests = usePendingJoinRequests(repo.path ?? "", pending);
  const context: TabContext = {
    repo,
    workspace,
    transfer: transfer.run,
    recoveryTargets: recovery.join("\n"),
    rememberRecovery: (targets) =>
      setRecovery((prior) => [...new Set([...prior, ...targets.split("\n")])]),
    clearRecovery: (target) => setRecovery((prior) => prior.filter((item) => item !== target)),
  };

  return (
    <Box
      minH="calc(100vh - 72px)"
      px={{ base: "4", md: "7", lg: "12" }}
      py={{ base: "7", lg: "10" }}
      bg="bg.page"
    >
      <Box maxW="1120px" mx="auto">
        <Flex align={{ base: "start", sm: "center" }} justify="space-between" gap="4" mb="7">
          <RepositoryTitle repo={repo} />
        </Flex>

        {pending ? (
          <PendingApproval fingerprint={waitingAs ?? ""} onCheck={workspace.recheck}>
            {workspace.error && workspace.error.code !== "not_member" && (
              <ErrorAlert error={workspace.error} />
            )}
          </PendingApproval>
        ) : (
          <>
            {workspace.error && (
              <Box mb="4">
                <ErrorAlert error={workspace.error} onDismiss={() => workspace.setError(null)} />
              </Box>
            )}
            {tab !== "members" && (
              <JoinRequestsBanner count={joinRequests.count} onReview={() => setTab("members")} />
            )}
            <DashboardTabs
              tab={tab}
              onTabChange={(value) => {
                // Leaving the member list, the admin may have approved someone.
                if (tab === "members") void joinRequests.check();
                setTab(value);
              }}
              context={context}
            />
          </>
        )}
        {transfer.modal}
      </Box>
    </Box>
  );
}

function DashboardTabs({
  tab,
  onTabChange,
  context,
}: {
  tab: string;
  onTabChange: (value: string) => void;
  context: TabContext;
}) {
  return (
    <Tabs.Root
      value={tab}
      onValueChange={(details) => onTabChange(details.value)}
      lazyMount
      unmountOnExit
      variant="line"
    >
      <Tabs.List w="full" h="auto" display="flex" gap="0" overflow="hidden">
        {tabs.map((tab) => (
          <DashboardTab key={tab.value} value={tab.value} icon={tab.icon} label={tab.label()} />
        ))}
      </Tabs.List>
      {tabs.map((tab) => (
        <DashboardTabContent key={tab.value} value={tab.value}>
          {tab.render(context)}
        </DashboardTabContent>
      ))}
    </Tabs.Root>
  );
}

/**
 * The repository's name; it opens the repository on GitHub when it has a
 * GitHub remote.
 */
function RepositoryTitle({ repo }: { repo: RepoInfo }) {
  const name = repo.owner && repo.repo ? `${repo.owner}/${repo.repo}` : "";
  return (
    <Heading
      as="h1"
      color="fg.default"
      fontSize="3xl"
      fontWeight="extrabold"
      letterSpacing="tight"
      title={repo.path}
    >
      {name ? (
        <styled.button
          type="button"
          display="inline-flex"
          alignItems="center"
          gap="2.5"
          cursor="pointer"
          font="inherit"
          color="inherit"
          _hover={{ textDecoration: "underline" }}
          onClick={() => openURL(`https://github.com/${name}`)}
        >
          <SiGithub size={24} aria-hidden="true" />
          {name}
        </styled.button>
      ) : (
        folderName(repo.path)
      )}
    </Heading>
  );
}
