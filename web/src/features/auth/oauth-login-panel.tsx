import { useRef, useState } from "react";
import { HStack, VStack } from "styled-system/jsx";
import { Button, Heading, Spinner, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { toDisplayError, displayError, type DisplayError } from "../../lib/app-error";
import { copySecret } from "../../lib/clipboard";
import { useAction } from "../../lib/use-action";
import { useOpenURL } from "../../lib/use-host";
import { OAuthState, type OAuthStart } from "../../lib/types";
import { PageCenter } from "../../components/layout";
import type { GitHubLogin } from "./use-github-login";
import { m } from "../../paraglide/messages";
import type { LoginStatus } from "./login-flow";

/**
 * A sign-in in progress, alone on the page: the code to enter on GitHub and
 * how the sign-in goes. onCancel replaces login.cancel when leaving does more.
 */
export function LoginInProgress({
  start,
  login,
  onCancel = login.cancel,
}: {
  start: OAuthStart;
  login: GitHubLogin;
  onCancel?: () => Promise<void>;
}) {
  return (
    <PageCenter>
      <OAuthLoginPanel
        userCode={start.user_code}
        verificationURI={start.verification_uri}
        status={login.status}
        expiresIn={login.expiresIn}
        onCancel={onCancel}
        onRetry={() => {
          login.reset();
          return login.begin();
        }}
      />
    </PageCenter>
  );
}

function OAuthLoginPanel({
  userCode,
  verificationURI,
  status,
  expiresIn,
  onCancel,
  onRetry,
}: {
  /** The Device Flow code to enter at verificationURI. */
  userCode: string;
  verificationURI: string;
  status: LoginStatus | null;
  expiresIn: number;
  onCancel: () => Promise<void>;
  onRetry: () => Promise<void>;
}) {
  const openURL = useOpenURL();
  const action = useAction();
  // Claim synchronously: React may not have disabled the other button yet.
  const acting = useRef(false);
  async function runAction(next: () => Promise<void>) {
    if (acting.current) return;
    acting.current = true;
    try {
      await action.run(next);
    } finally {
      acting.current = false;
    }
  }
  const [copiedCode, setCopiedCode] = useState("");
  const [copyError, setCopyError] = useState<DisplayError | null>(null);
  const terminal =
    status !== null &&
    status.state !== OAuthState.$zero &&
    status.state !== OAuthState.OAuthPending;

  return (
    <VStack gap={5} w="full" maxW="480px" alignItems="stretch">
      <Heading as="h1" size="2xl" fontWeight="extrabold" textAlign="center">
        {m.auth_authorizeTitle()}
      </Heading>

      <VStack gap={2} alignItems="center">
        <Text fontSize="sm" color="fg.muted">
          {m.auth_deviceInstruction({ url: verificationURI })}
        </Text>
        <Text
          fontSize="3xl"
          fontWeight="bold"
          fontFamily="mono"
          letterSpacing="widest"
          userSelect="all"
        >
          {userCode}
        </Text>
      </VStack>

      <HStack justifyContent="center" flexWrap="wrap" gap="3">
        <Button
          variant="outline"
          disabled={terminal}
          onClick={async () => {
            setCopyError(null);
            try {
              await copySecret(userCode);
              setCopiedCode(userCode);
            } catch (err) {
              setCopyError(toDisplayError(err));
            }
          }}
        >
          {m.auth_copyCode()}
        </Button>
        <Button variant="outline" disabled={terminal} onClick={() => openURL(verificationURI)}>
          {m.auth_openBrowser()}
        </Button>
      </HStack>
      {copiedCode === userCode && (
        <Text role="status" textAlign="center">
          {m.auth_codeCopied()}
        </Text>
      )}
      {copyError && <ErrorAlert error={copyError} onDismiss={() => setCopyError(null)} />}

      {!terminal && status?.state === OAuthState.OAuthPending && (
        <HStack justifyContent="center">
          <Spinner size="sm" color="accent.default" />
          <Text fontSize="sm">{m.auth_waiting()}</Text>
          <Text fontSize="xs" color="fg.muted">
            {m.auth_expiresIn({ seconds: expiresIn })}
          </Text>
        </HStack>
      )}
      {status?.state === OAuthState.OAuthDenied && (
        <ErrorAlert error={displayError("access_denied")} />
      )}
      {status?.state === OAuthState.OAuthExpired && (
        <ErrorAlert error={displayError("authentication_expired")} />
      )}
      {status?.state === OAuthState.OAuthError && (
        <ErrorAlert error={status.error ?? displayError("internal")} />
      )}

      {action.error && <ErrorAlert error={action.error} onDismiss={() => action.setError(null)} />}

      <HStack justifyContent="center" flexWrap="wrap" gap="2">
        {terminal && (
          <Button
            bg="accent.default"
            color="accent.fg"
            fontWeight="semibold"
            h="auto"
            minH="38px"
            disabled={action.busy}
            onClick={() => void runAction(onRetry)}
          >
            {m.auth_tryAgain()}
          </Button>
        )}
        <Button
          variant="ghost"
          h="auto"
          minH="38px"
          color="fg.muted"
          disabled={action.busy}
          onClick={() => void runAction(onCancel)}
        >
          {m.auth_cancel()}
        </Button>
      </HStack>
    </VStack>
  );
}
