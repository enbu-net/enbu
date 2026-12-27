import { createRootRoute, Link, Outlet, useNavigate, useRouterState } from "@tanstack/react-router";
import { FolderOpen, Settings, X } from "lucide-react";
import { Flex, styled } from "styled-system/jsx";
import { ErrorAlert } from "../components/error-alert";
import { Button, Text } from "../components/ui";
import { UserErrorGate } from "../components/user-error-gate";
import { Sidebar } from "../features/repository/sidebar";
import { useOpenRepository } from "../features/repository/use-repositories";
import { SessionProvider, useSession } from "../lib/session";
import { m } from "../paraglide/messages";
import { useSettingsStatus } from "../lib/use-settings";

export const Route = createRootRoute({
  component: RootWithProviders,
});

function RootWithProviders() {
  const path = useRouterState({ select: (state) => state.location.pathname });
  // The Windows setup program shows only its own screen, before any
  // workspace or account exists.
  if (path === "/setup") {
    return (
      <UserErrorGate>
        <Outlet />
      </UserErrorGate>
    );
  }
  return (
    <UserErrorGate>
      <SessionProvider>
        <RootLayout />
      </SessionProvider>
    </UserErrorGate>
  );
}

function RootLayout() {
  const { loading, repo, repoError } = useSession();
  const { failed: settingsFailed } = useSettingsStatus();
  const navigate = useNavigate();
  const path = useRouterState({ select: (state) => state.location.pathname });
  const settingsOpen = path === "/settings" || path === "/add-account";
  const openFolder = useOpenRepository(() => {
    if (settingsOpen) void navigate({ to: "/" });
  });
  return (
    <>
      {/* Past the header and the sidebar to the screen itself. */}
      <styled.a
        href="#main"
        position="absolute"
        top="2"
        left="2"
        zIndex="20"
        px="3"
        py="2"
        borderRadius="md"
        bg="bg.surface"
        color="fg.default"
        fontWeight="semibold"
        boxShadow="dropdown"
        transform="translateY(-200%)"
        _focusVisible={{ transform: "none" }}
        onClick={(event) => {
          // The router owns the URL, so focus the target without navigating.
          event.preventDefault();
          document.getElementById("main")?.focus();
        }}
      >
        {m.common_skipToContent()}
      </styled.a>
      <styled.header
        display="flex"
        h="72px"
        alignItems="center"
        justifyContent="space-between"
        px={{ base: "4", md: "5.5" }}
        bg="bg.surface"
        borderBottomWidth="1px"
        borderColor="border.default"
        position="sticky"
        top="0"
        zIndex="10"
      >
        <Flex align="center" gap="2">
          <Text as="span" fontSize="2xl" aria-hidden="true">
            💃
          </Text>
          <Text fontWeight="extrabold" fontSize="2xl" letterSpacing="tight">
            enbu
          </Text>
        </Flex>
        {/* Welcome and workspace read errors already offer a folder picker. */}
        <Flex display={{ base: "inline-flex", md: "none" }} align="center" gap="3" color="fg.muted">
          {repo?.path && !repoError && (
            <Button
              size="sm"
              variant="outline"
              loading={openFolder.busy}
              onClick={() => void openFolder.browse()}
            >
              <FolderOpen size={16} aria-hidden="true" />
              {m.welcome_openFolder()}
            </Button>
          )}
          {/* The settings link also leads back while the sidebar is hidden. */}
          <Link
            to={settingsOpen ? "/" : "/settings"}
            style={{ display: "inline-flex", color: "inherit" }}
            aria-label={settingsOpen ? m.common_close() : m.settings_title()}
            title={settingsOpen ? m.common_close() : m.settings_title()}
          >
            {settingsOpen ? (
              <X size={20} aria-hidden="true" />
            ) : (
              <Settings size={20} aria-hidden="true" />
            )}
          </Link>
        </Flex>
      </styled.header>
      <Flex minH="calc(100vh - 72px)">
        {/* Folder navigation is independent of a selected folder's sign-in refresh. */}
        {(repo !== null || !loading) && (
          <Sidebar
            settingsOpen={settingsOpen}
            onOpenSettings={() => void navigate({ to: "/settings" })}
            onCloseSettings={() => void navigate({ to: "/" })}
          />
        )}
        <styled.main id="main" tabIndex={-1} flex="1" minW="0" outline="none">
          {settingsFailed && (
            <styled.div p="4" role="alert" color="fg.default" bg="status.dangerMuted">
              <Text fontSize="sm">{m.settings_persistenceFailed()}</Text>
            </styled.div>
          )}
          {openFolder.error && (
            <styled.div p="4" role="alert">
              <ErrorAlert error={openFolder.error} onDismiss={() => openFolder.setError(null)} />
            </styled.div>
          )}
          <Outlet />
        </styled.main>
      </Flex>
    </>
  );
}
