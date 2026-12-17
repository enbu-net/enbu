import { useState } from "react";
import { createFileRoute } from "@tanstack/react-router";
import { VStack } from "styled-system/jsx";
import { ErrorAlert } from "../components/error-alert";
import { Button, Spinner, Text } from "../components/ui";
import { PageCenter } from "../components/layout";
import { Artifacts } from "../features/artifact/artifacts";
import { DesktopDrafts } from "../features/artifact/use-desktop-drafts";
import type { DotenvDraft } from "../features/artifact/dotenv-draft";
import { SignIn } from "../features/auth/sign-in";
import { RepositorySetup } from "../features/repository/repository-setup";
import { needsGitHubSignIn } from "../features/repository/setup-step";
import { Welcome } from "../features/repository/welcome";
import type { DisplayError } from "../lib/app-error";
import { dotenvDraftOwner } from "../lib/dotenv-draft-owner";
import { useSession } from "../lib/session";
import { m } from "../paraglide/messages";

export const Route = createFileRoute("/")({
  component: HomePage,
});

export function HomePage() {
  const { status, loading, error, repoError, repo } = useSession();
  const [drafts] = useState(() => new Map<string, DotenvDraft>());

  if (repoError) return <ReadFailed error={repoError} />;
  if (error && !repo) return <ReadFailed error={error} />;
  if (loading || !repo) {
    return (
      <PageCenter>
        <VStack gap={3} role="status">
          <Spinner size="xl" color="accent.default" />
          <Text color="fg.muted">{m.common_loading()}</Text>
        </VStack>
      </PageCenter>
    );
  }
  if (!repo.path) return <Welcome />;
  if (repo.artifact && needsGitHubSignIn(status, repo.storage ?? "")) return <SignIn />;
  if (repo.artifact && error && !status) return <ReadFailed error={error} />;
  if (repo.artifact)
    return (
      <DesktopDrafts.Provider value={drafts}>
        <Artifacts
          key={JSON.stringify([repo.path, repo.artifact, repo.storage, dotenvDraftOwner(status)])}
          path={repo.path}
          selection={repo.artifact}
        />
      </DesktopDrafts.Provider>
    );
  return <RepositorySetup key={repo.path} path={repo.path} />;
}

/** Why the repository or the sign-in could not be read, with a retry. */
function ReadFailed({ error }: { error: DisplayError }) {
  const { reloadAll } = useSession();
  return (
    <PageCenter>
      <VStack gap={3} maxW="md">
        <ErrorAlert error={error} />
        <Button variant="outline" onClick={() => void reloadAll()}>
          {m.common_retry()}
        </Button>
      </VStack>
    </PageCenter>
  );
}
