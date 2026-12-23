import { Box, Grid, VStack } from "styled-system/jsx";
import { Button, Heading, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { useSession } from "../../lib/session";
import { useOpenRepository } from "./use-repositories";
import { Recent, Start } from "./welcome-start";
import { LoginInProgress } from "../auth/oauth-login-panel";
import { useGitHubLogin } from "../auth/use-github-login";
import { m } from "../../paraglide/messages";
import { Walkthrough } from "./walkthrough";

/**
 * The first screen, while no repository is open: ways to open one, the
 * repositories opened before, and the steps from sign-in to reading the team's
 * secrets, as VS Code's welcome page shows its start actions and walkthroughs.
 */
export function Welcome() {
  const { status, error: statusError, reloadAll } = useSession();
  const { busy: opening, error, setError, browse, select } = useOpenRepository();
  const login = useGitHubLogin(reloadAll);
  const shownError = error ?? login.error;

  if (login.start) return <LoginInProgress start={login.start} login={login} />;

  return (
    <Box maxW="5xl" mx="auto" px={{ base: "4", md: "10" }} py={{ base: "8", md: "14" }}>
      <Box mb="10">
        <Heading as="h1" size="3xl" fontWeight="extrabold">
          enbu
        </Heading>
        <Text color="fg.muted" mt="1">
          {m.welcome_tagline()}
        </Text>
      </Box>
      {statusError && !status && (
        <VStack mb="6" gap="3" alignItems="stretch">
          <ErrorAlert error={statusError} />
          <Button variant="outline" alignSelf="start" onClick={() => void reloadAll()}>
            {m.common_retry()}
          </Button>
        </VStack>
      )}
      {shownError && (
        <Box mb="6">
          <ErrorAlert
            error={shownError}
            onDismiss={() => {
              setError(null);
              login.clearError();
            }}
          />
        </Box>
      )}
      <Grid columns={{ base: 1, md: 2 }} gap={{ base: "10", md: "14" }} alignItems="start">
        <VStack gap="10" alignItems="stretch">
          <Start
            opening={opening}
            onBrowse={browse}
            onOpenPath={async (path) => {
              await select(path);
            }}
          />
          <Recent onOpen={(path) => void select(path)} disabled={opening} />
        </VStack>
        <Walkthrough
          signedIn={status?.authenticated ?? false}
          username={status?.username ?? ""}
          signingIn={login.starting}
          opening={opening}
          onSignIn={login.begin}
          onBrowse={browse}
        />
      </Grid>
    </Box>
  );
}
