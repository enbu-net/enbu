import { createFileRoute } from "@tanstack/react-router";
import { VStack } from "styled-system/jsx";
import { ErrorAlert } from "../components/error-alert";
import { Button, Spinner, Text } from "../components/ui";
import { PageCenter } from "../components/layout";
import { Artifacts } from "../features/artifact/artifacts";
import { SignIn } from "../features/auth/sign-in";
import { Dashboard } from "../features/dashboard/dashboard";
import { RepositorySetup } from "../features/repository/repository-setup";
import { setupStep } from "../features/repository/setup-step";
import { Welcome } from "../features/repository/welcome";
import { useSession } from "../lib/session";
import { m } from "../paraglide/messages";

export const Route = createFileRoute("/")({
  component: HomePage,
});

/**
 * Leads the person through each step enbu needs, in order: choose a
 * repository on the welcome screen, sign in when its storage is on GHCR, set
 * it up, then work in the dashboard.
 */
export function HomePage() {
  const { status, loading, error, repo } = useSession();

  if (error && !repo) return <ReadFailed />;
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
  if (repo.artifact)
    return (
      <Artifacts
        key={JSON.stringify([repo.path, repo.artifact])}
        path={repo.path}
        selection={repo.artifact}
      />
    );
  const step = setupStep(repo);
  // An unconfigured workspace must choose storage before we know whether it
  // needs a GitHub account.
  if (step !== "found" && !status?.authenticated && !status?.workspace_configured) {
    // A sign-in that could not be read is not a missing one.
    return error && !status ? <ReadFailed /> : <SignIn />;
  }
  if (step)
    return (
      <RepositorySetup
        key={JSON.stringify([repo.path, step])}
        step={step}
        storageDraft={repo.storage_draft ?? undefined}
      />
    );
  return <Dashboard key={repo.path} repo={repo} />;
}

/** Why the repository or the sign-in could not be read, with a retry. */
function ReadFailed() {
  const { error, reloadAll } = useSession();
  return (
    <PageCenter>
      <VStack gap={3} maxW="md">
        {error && <ErrorAlert error={error} />}
        <Button variant="outline" onClick={() => void reloadAll()}>
          {m.common_retry()}
        </Button>
      </VStack>
    </PageCenter>
  );
}
