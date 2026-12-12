import { useState, type ReactNode } from "react";
import { VStack, styled } from "styled-system/jsx";
import { Button, Heading, Input, Text, Textarea } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import type { DisplayError } from "../../lib/app-error";
import { useSession } from "../../lib/session";
import { m } from "../../paraglide/messages";
import { AddAccount } from "../auth/add-account";
import { SetupScreen, primaryButton, DeviceNameField, InitDone, Command } from "./setup-parts";
import { needsGitHubSignIn, type SetupStep } from "./setup-step";
import { useRepositorySetup, type RepositorySetupState } from "./use-repository-setup";

/** Sets up enbu in a selected folder, as `enbu init` does. */
export function RepositorySetup({
  step,
  storageDraft,
}: {
  step: SetupStep;
  storageDraft?: string | undefined;
}) {
  const setup = useRepositorySetup(step);
  const { action, name, setName } = setup;
  if (setup.done) return <InitDone result={setup.done} onContinue={setup.continueAfterDone} />;
  const deviceName = <DeviceNameField value={name} onChange={setName} />;
  if (step === "found") {
    return <FoundWorkspace setup={setup} storageDraft={storageDraft} deviceName={deviceName} />;
  }
  return (
    <SetupScreen
      title={m.init_title()}
      description={m.init_joinDescription()}
      error={action.error}
      onDismissError={() => action.setError(null)}
    >
      {deviceName}
      <Button
        {...primaryButton}
        loading={action.busy}
        onClick={() => void setup.joinConfigured(false)}
      >
        {m.init_action()}
      </Button>
      {action.error?.code === "trust_root_changed" && (
        <VStack alignItems="stretch" gap="2">
          <Button
            variant="outline"
            borderColor="status.danger"
            color="status.danger"
            loading={action.busy}
            onClick={() => void setup.joinConfigured(true)}
          >
            {m.init_acceptNewGenesis()}
          </Button>
          <Text fontSize="sm">{m.init_newGenesis()}</Text>
          <Command>{action.error.params.configured ?? ""}</Command>
          <Text fontSize="sm" color="fg.muted">
            {m.init_acceptNewGenesisHint()}
          </Text>
        </VStack>
      )}
    </SetupScreen>
  );
}

/** Founds a workspace in a storage the person may change from the suggested one. */
function FoundWorkspace({
  setup,
  storageDraft,
  deviceName,
}: {
  setup: RepositorySetupState;
  storageDraft?: string | undefined;
  deviceName: ReactNode;
}) {
  const { action, suggested } = setup;
  const { status } = useSession();
  // null until the person edits it: the field shows the suggestion meanwhile.
  const [edited, setStorage] = useState<string | null>(storageDraft || null);
  const [signingIn, setSigningIn] = useState(false);
  const [invite, setInvite] = useState("");
  const storage = edited ?? suggested ?? "";

  // A rejected code is shown at the field it belongs to.
  const inviteError = action.error?.code === "invite_invalid" ? action.error : null;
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
      description={m.init_foundDescription()}
      error={inviteError ? null : action.error}
      onDismissError={() => action.setError(null)}
    >
      {deviceName}
      <InviteJoin
        invite={invite}
        error={inviteError}
        loading={action.busy}
        onChange={(value) => {
          setInvite(value);
          if (inviteError) action.setError(null);
        }}
        onJoin={() => void setup.join(invite)}
      />
      <Heading as="h2" size="md" fontWeight="bold" mt="2">
        {m.init_foundNew()}
      </Heading>
      <VStack alignItems="stretch" gap="1">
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
      </VStack>
      {!url && suggested && (
        <Button variant="outline" onClick={() => setStorage(suggested)}>
          {suggested}
        </Button>
      )}
      {setup.suggestionError && !url && (
        <VStack alignItems="stretch" gap="2">
          <ErrorAlert error={setup.suggestionError} />
          <Button variant="outline" loading={action.busy} onClick={() => void setup.checkAgain()}>
            {m.init_checkAgain()}
          </Button>
        </VStack>
      )}
      {suggested === "" && !url && (
        <VStack alignItems="stretch" gap="2">
          <Text fontSize="sm">{m.init_noSuggestion()}</Text>
          <Button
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
      <Button
        {...primaryButton}
        loading={action.busy}
        disabled={!url}
        onClick={() => {
          if (needsGitHub) setSigningIn(true);
          else void setup.found(url);
        }}
      >
        {needsGitHub ? m.auth_connect() : m.init_found()}
      </Button>
      {!needsGitHub && (
        <VStack alignItems="stretch" gap="2">
          <Button
            variant="outline"
            disabled={!url || action.busy}
            onClick={() => void setup.foundArtifact(url)}
          >
            {m.artifact_init()}
          </Button>
          <Text color="fg.muted" fontSize="sm">
            {m.artifact_initHelp()}
          </Text>
        </VStack>
      )}
    </SetupScreen>
  );
}

/** Joins the workspace of an invite code; a rejected code shows at the field. */
function InviteJoin({
  invite,
  error,
  loading,
  onChange,
  onJoin,
}: {
  invite: string;
  error: DisplayError | null;
  loading: boolean;
  onChange: (value: string) => void;
  onJoin: () => void;
}) {
  return (
    <VStack alignItems="stretch" gap="2" as="section" aria-labelledby="init-join-heading">
      <Heading as="h2" id="init-join-heading" size="md" fontWeight="bold">
        {m.init_joinWithInvite()}
      </Heading>
      <styled.label htmlFor="init-invite" fontSize="sm" color="fg.muted">
        {m.init_inviteHint()}
      </styled.label>
      <Textarea
        id="init-invite"
        value={invite}
        rows={3}
        autoComplete="off"
        spellCheck={false}
        fontFamily="mono"
        fontSize="sm"
        onChange={(e) => onChange(e.target.value)}
        aria-invalid={error ? true : undefined}
        aria-describedby={error ? "init-invite-error" : undefined}
        borderColor="border.default"
        borderRadius="md"
      />
      {error && <ErrorAlert id="init-invite-error" error={error} />}
      <Button {...primaryButton} loading={loading} disabled={invite.trim() === ""} onClick={onJoin}>
        {m.init_join()}
      </Button>
    </VStack>
  );
}
