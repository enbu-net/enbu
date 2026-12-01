import { useState, type ReactNode } from "react";
import { VStack, styled } from "styled-system/jsx";
import { Button, Heading, Input, Text, Textarea } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import type { DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { useSession } from "../../lib/session";
import type { InitResult, RepoInfo } from "../../lib/types";
import { useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";
import { m } from "../../paraglide/messages";
import { AddAccount } from "../auth/add-account";
import {
  SetupScreen,
  primaryButton,
  useDeviceName,
  DeviceNameField,
  InitDone,
  Command,
} from "./setup-parts";

/**
 * The step a selected folder still needs before enbu can manage it, if any:
 * founding a workspace, or joining the one enbu.toml names. Any folder will
 * do; Git is not needed.
 */
export type SetupStep = "found" | "join";

export function setupStep(repo: RepoInfo): SetupStep | null {
  if (repo.initialized) return null;
  return repo.storage_configured ? "join" : "found";
}

/** No storage: Initialize suggests one, or joins the one enbu.toml names. */
const noStorage = "";

/** Sets up enbu in a selected folder, as `enbu init` does. */
export function RepositorySetup({
  step,
  storageDraft,
}: {
  step: SetupStep;
  storageDraft?: string;
}) {
  const { reloadAll } = useSession();
  const action = useAction();
  const dismiss = () => action.setError(null);
  const [done, setDone] = useState<InitResult | null>(null);
  const [name, setName] = useDeviceName();

  if (done) return <InitDone result={done} onContinue={reloadAll} />;

  async function initialize(storage: string, acceptNewGenesis: boolean) {
    const result = await backend.Initialize(storage, acceptNewGenesis, name.trim());
    // Founding leaves the person something to do first. A device waiting for
    // approval goes on to the dashboard, which waits with it.
    if (result.founded || result.replaced_genesis) setDone(result);
    else await reloadAll();
  }

  return step === "found" ? (
    <FoundWorkspace
      action={action}
      storageDraft={storageDraft}
      deviceName={<DeviceNameField value={name} onChange={setName} />}
      onFound={(storage) => initialize(storage, false)}
      onJoin={async (code) => {
        await backend.AcceptInvite(code);
        await initialize(noStorage, false);
      }}
    />
  ) : (
    <SetupScreen
      title={m.init_title()}
      description={m.init_joinDescription()}
      error={action.error}
      onDismissError={dismiss}
    >
      <DeviceNameField value={name} onChange={setName} />
      <Button
        {...primaryButton}
        loading={action.busy}
        onClick={() => void action.run(() => initialize(noStorage, false))}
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
            onClick={() => void action.run(() => initialize(noStorage, true))}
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
  action,
  storageDraft,
  deviceName,
  onFound,
  onJoin,
}: {
  action: ReturnType<typeof useAction>;
  storageDraft?: string;
  deviceName: ReactNode;
  /** Joins the workspace of an invite code instead of founding one. */
  onJoin: (code: string) => Promise<void>;
  onFound: (storage: string) => Promise<void>;
}) {
  const { reloadRepo, status } = useSession();
  // null until the person edits it: the field shows the suggestion meanwhile.
  const [edited, setStorage] = useState<string | null>(storageDraft || null);
  const [signingIn, setSigningIn] = useState(false);
  const [invite, setInvite] = useState("");
  // null while asking, "" when no signed-in account can supply a default.
  const suggestion = useQuery("storage-suggestion", () => backend.SuggestStorage().catch(() => ""));
  const suggested = suggestion.data ?? null;
  const suggest = suggestion.reload;
  const storage = edited ?? suggested ?? "";

  // A rejected code is shown at the field it belongs to.
  const inviteError = action.error?.code === "invite_invalid" ? action.error : null;
  const url = storage.trim();
  const needsGitHub =
    status?.authenticated === false && url.toLowerCase().startsWith("oci://ghcr.io/");
  if (signingIn) {
    return (
      <AddAccount
        onDone={() => {
          setSigningIn(false);
          void suggest();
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
        onJoin={() => void action.run(() => onJoin(invite))}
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
      {suggested === "" && !url && (
        <VStack alignItems="stretch" gap="2">
          <Text fontSize="sm">{m.init_noSuggestion()}</Text>
          <Button
            variant="outline"
            loading={action.busy}
            onClick={() => {
              if (status?.authenticated === false) setSigningIn(true);
              else
                void action.run(async () => {
                  await reloadRepo();
                  await suggest();
                });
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
          else void action.run(() => onFound(url));
        }}
      >
        {needsGitHub ? m.auth_connect() : m.init_found()}
      </Button>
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
