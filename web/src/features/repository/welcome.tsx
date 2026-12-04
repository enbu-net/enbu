import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { FolderOpen, TextCursorInput } from "lucide-react";
import { Box, Grid, HStack, VStack, styled } from "styled-system/jsx";
import { Button, Heading, Input, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { PageCenter } from "../../components/layout";
import { useSession } from "../../lib/session";
import { useOpenRepository, useRecentRepositories } from "./use-repositories";
import { OAuthLoginPanel } from "../auth/oauth-login-panel";
import { useGitHubLogin } from "../auth/use-github-login";
import { m } from "../../paraglide/messages";
import { WelcomeSection, Walkthrough } from "./walkthrough";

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

  if (login.start) {
    return (
      <PageCenter>
        <OAuthLoginPanel
          userCode={login.start.user_code}
          verificationURI={login.start.verification_uri}
          status={login.status}
          expiresIn={login.expiresIn}
          onCancel={login.cancel}
          onRetry={login.reset}
        />
      </PageCenter>
    );
  }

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

/** A start action: an icon and a label in the accent color, like VS Code's. */
function StartAction({
  icon,
  children,
  disabled,
  onClick,
}: {
  icon: ReactNode;
  children: ReactNode;
  disabled?: boolean;
  onClick: () => void;
}) {
  return (
    <styled.button
      type="button"
      display="inline-flex"
      alignItems="center"
      gap="2"
      py="1"
      color="accent.text"
      cursor="pointer"
      textAlign="start"
      _hover={{ textDecoration: "underline" }}
      _disabled={{ opacity: 0.5, cursor: "not-allowed" }}
      disabled={disabled}
      onClick={onClick}
    >
      {icon}
      {children}
    </styled.button>
  );
}

function Start({
  opening,
  onBrowse,
  onOpenPath,
}: {
  opening: boolean;
  onBrowse: () => void;
  onOpenPath: (path: string) => Promise<void>;
}) {
  const [typing, setTyping] = useState(false);
  const [path, setPath] = useState("");
  const pathId = useId();
  const pathRef = useRef<HTMLInputElement>(null);

  // The field appears because the person asked to type a path: take them there.
  useEffect(() => {
    if (typing) pathRef.current?.focus();
  }, [typing]);

  return (
    <WelcomeSection title={m.welcome_start()}>
      <VStack gap="1" alignItems="start">
        <StartAction
          icon={<FolderOpen size={18} aria-hidden="true" />}
          disabled={opening}
          onClick={onBrowse}
        >
          {m.welcome_openFolder()}
        </StartAction>
        <StartAction
          icon={<TextCursorInput size={18} aria-hidden="true" />}
          onClick={() => setTyping((open) => !open)}
        >
          {m.welcome_enterPath()}
        </StartAction>
      </VStack>
      {typing && (
        // A form, so Enter submits natively, which an IME's confirming Enter does not.
        <styled.form
          mt="3"
          display="flex"
          flexDirection="column"
          gap="2"
          onSubmit={(event) => {
            event.preventDefault();
            if (path.trim()) void onOpenPath(path.trim());
          }}
        >
          <styled.label htmlFor={pathId} fontSize="sm" fontWeight="semibold">
            {m.repo_pathLabel()}
          </styled.label>
          <HStack>
            <Input
              id={pathId}
              value={path}
              onChange={(e) => setPath(e.target.value)}
              placeholder={m.repo_pathPlaceholder()}
              autoComplete="off"
              spellCheck={false}
              ref={pathRef}
              borderColor="border.strong"
              borderRadius="md"
            />
            <Button
              type="submit"
              bg="accent.default"
              color="accent.fg"
              fontWeight="semibold"
              flexShrink={0}
              loading={opening}
              disabled={!path.trim()}
            >
              {m.repo_continue()}
            </Button>
          </HStack>
        </styled.form>
      )}
    </WelcomeSection>
  );
}

function Recent({ onOpen, disabled }: { onOpen: (path: string) => void; disabled: boolean }) {
  const repos = useRecentRepositories();
  if (!repos) return null;
  return (
    <WelcomeSection title={m.welcome_recent()}>
      {repos.length === 0 ? (
        <Text fontSize="sm" color="fg.muted">
          {m.welcome_noRecent()}
        </Text>
      ) : (
        <styled.ul display="flex" flexDirection="column" gap="1">
          {repos.map((repo) => (
            <li key={repo.path}>
              <styled.button
                type="button"
                display="flex"
                gap="3"
                alignItems="baseline"
                w="full"
                py="1"
                textAlign="start"
                cursor="pointer"
                disabled={disabled}
                onClick={() => onOpen(repo.path ?? "")}
                _disabled={{ opacity: 0.5, cursor: "not-allowed" }}
                _hover={{ "& > span:first-child": { textDecoration: "underline" } }}
              >
                <styled.span color="accent.text" flexShrink={0}>
                  {repo.owner && repo.repo
                    ? `${repo.owner}/${repo.repo}`
                    : baseName(repo.path ?? "")}
                </styled.span>
                <styled.span fontSize="sm" color="fg.muted" truncate minW="0">
                  {repo.path}
                </styled.span>
              </styled.button>
            </li>
          ))}
        </styled.ul>
      )}
    </WelcomeSection>
  );
}

function baseName(path: string) {
  return (
    path
      .replace(/[\\/]+$/, "")
      .split(/[\\/]/)
      .pop() ?? path
  );
}
