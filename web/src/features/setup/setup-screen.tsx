import { CircleCheck, Download } from "lucide-react";
import { Flex, VStack, styled } from "styled-system/jsx";
import { ErrorAlert } from "../../components/error-alert";
import { Button, Heading, Spinner, Text } from "../../components/ui";
import type { SetupStatus } from "../../lib/types";
import { m } from "../../paraglide/messages";
import { setupAction, type SetupAction, type SetupPhase } from "./setup-plan";
import { useSetup } from "./use-setup";

const headings: Record<SetupAction, () => string> = {
  install: m.setup_installTitle,
  update: m.setup_updateTitle,
  reinstall: m.setup_reinstallTitle,
  downgrade: m.setup_downgradeTitle,
};

const buttons: Record<SetupAction, () => string> = {
  install: m.setup_install,
  update: m.setup_update,
  reinstall: m.setup_reinstall,
  downgrade: m.setup_downgrade,
};

/**
 * The Windows setup program's only screen: one button installs enbu for this
 * user, without an administrator, and a second opens it.
 */
export function SetupScreen() {
  const setup = useSetup();
  return (
    <Flex direction="column" minH="100vh" p="8" gap="6">
      <VStack gap="2" pt="6">
        <Text as="span" fontSize="5xl" aria-hidden="true">
          💃
        </Text>
        <Text fontWeight="extrabold" fontSize="3xl" letterSpacing="tight">
          enbu
        </Text>
      </VStack>
      <styled.main
        flex="1"
        display="flex"
        flexDirection="column"
        gap="5"
        p="6"
        borderRadius="xl"
        borderWidth="1px"
        borderColor="border.default"
        bg="bg.surface"
        boxShadow="dropdown"
      >
        {setup.error && <ErrorAlert error={setup.error} onDismiss={setup.dismissError} />}
        {setup.status ? (
          <SetupBody
            status={setup.status}
            phase={setup.phase}
            onInstall={() => void setup.install()}
            onLaunch={() => void setup.launch()}
          />
        ) : (
          setup.loading && (
            <Flex flex="1" align="center" justify="center">
              <Spinner aria-label={m.setup_loading()} />
            </Flex>
          )
        )}
      </styled.main>
    </Flex>
  );
}

type BodyProps = {
  status: SetupStatus;
  phase: SetupPhase;
  onInstall: () => void;
  onLaunch: () => void;
};

function SetupBody({ status, phase, onInstall, onLaunch }: BodyProps) {
  if (phase === "installed" || phase === "launching") {
    return <SetupDone launching={phase === "launching"} onLaunch={onLaunch} />;
  }
  const action = setupAction(status);
  const installing = phase === "installing";
  return (
    <>
      <VStack alignItems="stretch" gap="2" flex="1">
        <Heading as="h1" size="xl">
          {headings[action]()}
        </Heading>
        <Text color="fg.muted">{m.setup_description()}</Text>
        <Text fontSize="sm" color="fg.muted">
          {status.installedVersion
            ? m.setup_versions({ version: status.version, installed: status.installedVersion })
            : m.setup_version({ version: status.version })}
        </Text>
        <Text fontSize="sm" color="fg.muted">
          {m.setup_directory()}
        </Text>
        <styled.code fontFamily="mono" fontSize="xs" wordBreak="break-all">
          {status.directory}
        </styled.code>
      </VStack>
      <Text fontSize="sm" color="fg.muted" role="status" aria-live="polite">
        {installing ? m.setup_installing() : m.setup_dataStays()}
      </Text>
      <Button size="lg" loading={installing} onClick={onInstall}>
        <Download size={18} aria-hidden="true" />
        {buttons[action]()}
      </Button>
    </>
  );
}

function SetupDone({ launching, onLaunch }: { launching: boolean; onLaunch: () => void }) {
  return (
    <>
      <VStack alignItems="stretch" gap="3" flex="1" role="status" aria-live="polite">
        <Flex align="center" gap="2">
          <CircleCheck size={24} color="var(--colors-status-success)" aria-hidden="true" />
          <Heading as="h1" size="xl">
            {m.setup_doneTitle()}
          </Heading>
        </Flex>
        <Text color="fg.muted">{m.setup_doneStartMenu()}</Text>
        <Text color="fg.muted">{m.setup_donePin()}</Text>
      </VStack>
      <Button size="lg" loading={launching} onClick={onLaunch}>
        {m.setup_open()}
      </Button>
    </>
  );
}
