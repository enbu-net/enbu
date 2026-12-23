import { Download } from "lucide-react";
import { Flex, VStack, styled } from "styled-system/jsx";
import { ErrorAlert } from "../../components/error-alert";
import { Button, Spinner, Text } from "../../components/ui";
import type { SetupStatus } from "../../lib/types";
import { m } from "../../paraglide/messages";
import { setupAction, type SetupAction, type SetupPhase } from "./setup-plan";
import { useSetup } from "./use-setup";

// progressText is what screen readers announce while setup works.
function progressText(phase: SetupPhase): string {
  switch (phase) {
    case "installing":
      return m.setup_installing();
    case "launching":
      return m.setup_opening();
    case "ready":
    case "installed":
      return "";
  }
}

const buttons: Record<SetupAction, () => string> = {
  install: m.setup_install,
  update: m.setup_update,
  reinstall: m.setup_reinstall,
  downgrade: m.setup_downgrade,
};

/**
 * The Windows setup program's only screen: where enbu goes, and one button
 * that installs it for this user and opens it.
 */
export function SetupScreen() {
  const setup = useSetup();
  return (
    <Flex direction="column" minH="100vh" p="8" gap="6">
      <VStack gap="2" pt="10" flex="1" justify="center">
        <Text as="span" fontSize="6xl" aria-hidden="true">
          💃
        </Text>
        <styled.h1 fontWeight="extrabold" fontSize="3xl" letterSpacing="tight">
          enbu
        </styled.h1>
      </VStack>
      <styled.main display="flex" flexDirection="column" gap="4">
        <div role="alert">
          {setup.error && <ErrorAlert error={setup.error} onDismiss={setup.dismissError} />}
        </div>
        <styled.p srOnly role="status" aria-live="polite">
          {progressText(setup.phase)}
        </styled.p>
        {setup.status ? (
          <SetupBody
            status={setup.status}
            phase={setup.phase}
            onInstall={() => void setup.install()}
            onOpen={() => void setup.open()}
            onChangeDirectory={() => void setup.changeDirectory()}
          />
        ) : (
          setup.loading && (
            <Flex justify="center" py="6">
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
  onOpen: () => void;
  onChangeDirectory: () => void;
};

function SetupBody({ status, phase, onInstall, onOpen, onChangeDirectory }: BodyProps) {
  if (phase === "installed" || phase === "launching") {
    return (
      <Button
        size="lg"
        loading={phase === "launching"}
        loadingText={m.setup_open()}
        onClick={onOpen}
      >
        {m.setup_open()}
      </Button>
    );
  }
  const installing = phase === "installing";
  const label = buttons[setupAction(status)]();
  return (
    <>
      <Flex
        align="center"
        gap="3"
        p="3"
        borderRadius="lg"
        borderWidth="1px"
        borderColor="border.default"
        bg="bg.surface"
      >
        <VStack alignItems="stretch" gap="1" flex="1" minW="0">
          <Text fontSize="sm" color="fg.muted">
            {m.setup_directory()}
          </Text>
          <styled.code fontFamily="mono" fontSize="xs" wordBreak="break-all">
            {status.directory}
          </styled.code>
        </VStack>
        <Button variant="outline" size="sm" disabled={installing} onClick={onChangeDirectory}>
          {m.setup_change()}
        </Button>
      </Flex>
      <Button size="lg" loading={installing} loadingText={label} onClick={onInstall}>
        <Download size={18} aria-hidden="true" />
        {label}
      </Button>
    </>
  );
}
