import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Box, VStack, styled } from "styled-system/jsx";
import { hstack } from "styled-system/patterns";
import { Button, Heading, Input, Text, Textarea } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { PageCenter } from "../../components/layout";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { useSession } from "../../lib/session";
import type { InitResult, RepoInfo, StorageConfig } from "../../lib/types";
import { m } from "../../paraglide/messages";
import { AddAccount } from "../auth/add-account";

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

/**
 * Runs one setup action at a time and keeps its error, which every setup
 * screen shows the same way.
 */
function useAction() {
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<DisplayError | null>(null);
  async function run(action: () => Promise<void>) {
    setLoading(true);
    setError(null);
    try {
      await action();
    } catch (err) {
      setError(toDisplayError(err));
    } finally {
      setLoading(false);
    }
  }
  return { loading, error, setError, run };
}

function SetupScreen({
  title,
  description,
  error,
  onDismissError,
  children,
}: {
  title: string;
  description?: string;
  error: DisplayError | null;
  onDismissError: () => void;
  children: ReactNode;
}) {
  return (
    <PageCenter>
      <VStack gap={5} w="full" maxW="540px" alignItems="stretch">
        <Box>
          <Heading as="h1" size="2xl" fontWeight="extrabold" mb={description ? 2 : 0}>
            {title}
          </Heading>
          {description && <Text color="fg.muted">{description}</Text>}
        </Box>
        {error && <ErrorAlert error={error} onDismiss={onDismissError} />}
        {children}
      </VStack>
    </PageCenter>
  );
}

/** No storage: Initialize suggests one, or joins the one enbu.toml names. */
const noStorage: StorageConfig = {
  url: "",
  region: "",
  endpoint: "",
  path_style: false,
  plain_http: false,
};

const primaryButton = {
  bg: "accent.default",
  color: "accent.fg",
  fontWeight: "semibold",
  _disabled: { opacity: 0.5, cursor: "not-allowed" },
} as const;

/** Sets up enbu in a selected folder, as `enbu init` does. */
export function RepositorySetup({
  step,
  storageDraft,
}: {
  step: SetupStep;
  storageDraft?: StorageConfig;
}) {
  const { reloadRepo, refresh } = useSession();
  const action = useAction();
  const dismiss = () => action.setError(null);
  const [done, setDone] = useState<InitResult | null>(null);
  const [name, setName] = useDeviceName();

  async function latestRepository() {
    await refresh({ force: true, invalidate: true });
    await reloadRepo();
  }

  if (done) return <InitDone result={done} onContinue={latestRepository} />;

  async function initialize(storage: StorageConfig, acceptNewGenesis: boolean) {
    const result = await backend.Initialize(storage, acceptNewGenesis, name.trim());
    // Founding leaves the person something to do first. A device waiting for
    // approval goes on to the dashboard, which waits with it.
    if (result.founded || result.replaced_genesis) setDone(result);
    else await latestRepository();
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
        loading={action.loading}
        onClick={() => action.run(() => initialize(noStorage, false))}
      >
        {m.init_action()}
      </Button>
      {action.error?.code === "trust_root_changed" && (
        <VStack alignItems="stretch" gap="2">
          <Button
            variant="outline"
            borderColor="status.danger"
            color="status.danger"
            loading={action.loading}
            onClick={() => action.run(() => initialize(noStorage, true))}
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
  storageDraft?: StorageConfig;
  deviceName: ReactNode;
  /** Joins the workspace of an invite code instead of founding one. */
  onJoin: (code: string) => Promise<void>;
  onFound: (storage: StorageConfig) => Promise<void>;
}) {
  const { reloadRepo, status } = useSession();
  const [storage, setStorage] = useState<StorageConfig>(storageDraft ?? noStorage);
  const [signingIn, setSigningIn] = useState(false);
  const [invite, setInvite] = useState("");
  // null while asking, "" when no signed-in account can supply a default.
  const [suggested, setSuggested] = useState<string | null>(null);
  const set = (change: Partial<StorageConfig>) =>
    setStorage((current) => ({ ...current, ...change }));

  const suggest = useCallback(async () => {
    const value = await backend.SuggestStorage().catch(() => "");
    setSuggested(value);
    setStorage((current) => (current.url ? current : { ...current, url: value }));
  }, []);

  useEffect(() => {
    void suggest();
  }, [suggest]);

  // A rejected code is shown at the field it belongs to.
  const inviteError = action.error?.code === "invite_invalid" ? action.error : null;
  const url = storage.url.trim();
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
          onChange={(e) => {
            setInvite(e.target.value);
            if (inviteError) action.setError(null);
          }}
          aria-invalid={inviteError ? true : undefined}
          aria-describedby={inviteError ? "init-invite-error" : undefined}
          borderColor="border.default"
          borderRadius="md"
        />
        {inviteError && <ErrorAlert id="init-invite-error" error={inviteError} />}
        <Button
          {...primaryButton}
          loading={action.loading}
          disabled={invite.trim() === ""}
          onClick={() => void action.run(() => onJoin(invite))}
        >
          {m.init_join()}
        </Button>
      </VStack>
      <Heading as="h2" size="md" fontWeight="bold" mt="2">
        {m.init_foundNew()}
      </Heading>
      <VStack alignItems="stretch" gap="1">
        <styled.label htmlFor="init-storage" fontSize="sm" fontWeight="semibold">
          {m.init_storage()}
        </styled.label>
        <Input
          id="init-storage"
          value={storage.url}
          onChange={(e) => set({ url: e.target.value })}
          placeholder="oci://ghcr.io/OWNER/REPO-enbu"
          fontFamily="mono"
          h="auto"
          minH="38px"
          borderColor="border.default"
          borderRadius="md"
        />
        <Text fontSize="sm" color="fg.muted">
          {m.init_storageHint()}
        </Text>
      </VStack>
      {url.startsWith("s3://") && (
        <VStack alignItems="stretch" gap="2">
          <Input
            aria-label={m.init_region()}
            placeholder={m.init_region()}
            value={storage.region}
            onChange={(e) => set({ region: e.target.value })}
            h="auto"
            minH="38px"
            borderColor="border.default"
            borderRadius="md"
          />
          <Input
            aria-label={m.init_endpoint()}
            placeholder={m.init_endpoint()}
            value={storage.endpoint}
            onChange={(e) => set({ endpoint: e.target.value })}
            h="auto"
            minH="38px"
            borderColor="border.default"
            borderRadius="md"
          />
          <Option
            label={m.init_pathStyle()}
            checked={storage.path_style}
            onChange={(path_style) => set({ path_style })}
          />
        </VStack>
      )}
      {url.startsWith("oci://") && (
        <Option
          label={m.init_plainHttp()}
          checked={storage.plain_http}
          onChange={(plain_http) => set({ plain_http })}
        />
      )}
      {!url && suggested && (
        <Button variant="outline" onClick={() => set({ url: suggested })}>
          {suggested}
        </Button>
      )}
      {suggested === "" && !url && (
        <VStack alignItems="stretch" gap="2">
          <Text fontSize="sm">{m.init_noSuggestion()}</Text>
          <Button
            variant="outline"
            loading={action.loading}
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
        loading={action.loading}
        disabled={!url}
        onClick={() => {
          if (needsGitHub) setSigningIn(true);
          else void action.run(() => onFound({ ...storage, url }));
        }}
      >
        {needsGitHub ? m.auth_connect() : m.init_found()}
      </Button>
    </SetupScreen>
  );
}

/** The name this device asks to join under, starting from the suggested one. */
function useDeviceName() {
  const [name, setName] = useState("");
  const edited = useRef(false);
  useEffect(() => {
    void backend
      .SuggestDeviceName()
      .then((suggested) => {
        if (!edited.current) setName(suggested);
      })
      .catch(() => {});
  }, []);
  const change = (value: string) => {
    edited.current = true;
    setName(value);
  };
  return [name, change] as const;
}

function DeviceNameField({
  value,
  onChange,
}: {
  value: string;
  onChange: (value: string) => void;
}) {
  return (
    <VStack alignItems="stretch" gap="1">
      <styled.label htmlFor="init-device-name" fontSize="sm" fontWeight="semibold">
        {m.init_deviceName()}
      </styled.label>
      <Input
        id="init-device-name"
        value={value}
        maxLength={64}
        onChange={(e) => onChange(e.target.value)}
        h="auto"
        minH="38px"
        borderColor="border.default"
        borderRadius="md"
      />
      <Text fontSize="sm" color="fg.muted">
        {m.init_deviceNameHint()}
      </Text>
    </VStack>
  );
}

function Option({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <label className={hstack({ gap: "2", fontSize: "sm" })}>
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      {label}
    </label>
  );
}

/** What the person does next after founding, joining or replacing the trust root. */
function InitDone({ result, onContinue }: { result: InitResult; onContinue: () => Promise<void> }) {
  const ghcr = result.storage.startsWith("oci://ghcr.io/")
    ? result.storage.slice("oci://ghcr.io/".length).split("/")
    : null;
  return (
    <SetupScreen
      title={result.founded ? m.init_foundedTitle() : m.init_title()}
      error={null}
      onDismissError={() => {}}
    >
      {result.replaced_genesis && (
        <Text fontSize="sm">{m.init_replacedGenesis({ was: result.replaced_genesis })}</Text>
      )}
      {result.founded && (
        <Text>
          {ghcr && ghcr.length >= 2
            ? m.init_ghcrHint({ owner: ghcr[0], pkg: ghcr.slice(1).join("/") })
            : m.init_inviteNext()}
        </Text>
      )}
      <Button {...primaryButton} onClick={() => void onContinue()}>
        {m.init_continue()}
      </Button>
    </SetupScreen>
  );
}

function Command({ children }: { children: string }) {
  return (
    <styled.pre
      p="3"
      bg="bg.muted"
      borderRadius="md"
      fontFamily="mono"
      fontSize="sm"
      overflowX="auto"
    >
      {children}
    </styled.pre>
  );
}
