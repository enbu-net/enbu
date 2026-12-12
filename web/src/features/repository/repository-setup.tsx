import { useState } from "react";
import { VStack, styled } from "styled-system/jsx";
import { Button, Input, Text } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { useSession } from "../../lib/session";
import { m } from "../../paraglide/messages";
import { AddAccount } from "../auth/add-account";
import { SetupScreen, primaryButton } from "./setup-parts";
import { needsGitHubSignIn } from "./setup-step";
import { useRepositorySetup } from "./use-repository-setup";

export function RepositorySetup({ path }: { path: string }) {
  const setup = useRepositorySetup(path);
  const { action, suggested } = setup;
  const { status } = useSession();
  const [edited, setStorage] = useState<string | null>(null);
  const [signingIn, setSigningIn] = useState(false);
  const storage = edited ?? suggested ?? "";
  const url = storage.trim();
  const needsGitHub = needsGitHubSignIn(status, url);
  if (signingIn) {
    return (
      <AddAccount
        onDone={() => {
          setSigningIn(false);
          void setup.suggestAgain();
        }}
      />
    );
  }
  return (
    <SetupScreen
      title={m.init_title()}
      description={m.artifact_initHelp()}
      error={action.error}
      onDismissError={() => action.setError(null)}
    >
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (!url || action.busy) return;
          if (needsGitHub) setSigningIn(true);
          else void setup.create(url);
        }}
      >
        <VStack alignItems="stretch" gap="3">
          <styled.label htmlFor="init-storage" fontSize="sm" fontWeight="semibold">
            {m.init_storage()}
          </styled.label>
          <Input
            id="init-storage"
            value={storage}
            onChange={(e) => setStorage(e.target.value)}
            placeholder="oci://ghcr.io/OWNER/REPO-enbu"
            fontFamily="mono"
            h="auto"
            minH="38px"
            borderColor="border.default"
            borderRadius="md"
          />
          <Text fontSize="sm" color="fg.muted">
            {m.init_storageHint()} {m.init_storageOptions()}
          </Text>
          {!url && suggested && (
            <Button type="button" variant="outline" onClick={() => setStorage(suggested)}>
              {suggested}
            </Button>
          )}
          {setup.suggestionError && !url && (
            <VStack alignItems="stretch" gap="2">
              <ErrorAlert error={setup.suggestionError} />
              <Button
                type="button"
                variant="outline"
                loading={action.busy}
                onClick={() => void setup.checkAgain()}
              >
                {m.init_checkAgain()}
              </Button>
            </VStack>
          )}
          {suggested === "" && !url && (
            <VStack alignItems="stretch" gap="2">
              <Text fontSize="sm">{m.init_noSuggestion()}</Text>
              <Button
                type="button"
                variant="outline"
                loading={action.busy}
                onClick={() => {
                  if (status?.authenticated === false) setSigningIn(true);
                  else void setup.checkAgain();
                }}
              >
                {status?.authenticated === false ? m.auth_connect() : m.init_checkAgain()}
              </Button>
            </VStack>
          )}
          <Button {...primaryButton} type="submit" loading={action.busy} disabled={!url}>
            {needsGitHub ? m.auth_connect() : m.artifact_init()}
          </Button>
        </VStack>
      </form>
    </SetupScreen>
  );
}
