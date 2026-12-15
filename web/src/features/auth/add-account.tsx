import { useCallback } from "react";
import { VStack } from "styled-system/jsx";
import { PageCenter } from "../../components/layout";
import { Button, Heading, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { useSession } from "../../lib/session";
import { m } from "../../paraglide/messages";
import { LoginInProgress } from "./oauth-login-panel";
import { useGitHubLogin } from "./use-github-login";

export function AddAccount({ onDone }: { onDone: () => void }) {
  const { reloadAll } = useSession();
  const onSuccess = useCallback(async () => {
    await reloadAll();
    onDone();
  }, [reloadAll, onDone]);
  // The screen exists to add an account: the sign-in starts as it opens.
  const login = useGitHubLogin(onSuccess, { autoStart: true });
  async function cancel() {
    await login.cancel();
    onDone();
  }
  if (login.start) return <LoginInProgress start={login.start} login={login} onCancel={cancel} />;
  return (
    <PageCenter>
      <VStack gap="4" alignItems="stretch" w="full" maxW="480px">
        <Heading as="h1" size="2xl">
          {m.settings_addAccount()}
        </Heading>
        <Text>{m.auth_addAccountHint()}</Text>
        {login.error && <ErrorAlert error={login.error} onDismiss={login.clearError} />}
        <Button loading={login.starting} onClick={() => void login.begin()}>
          {m.auth_connect()}
        </Button>
        <Button variant="ghost" onClick={onDone}>
          {m.auth_cancel()}
        </Button>
      </VStack>
    </PageCenter>
  );
}
