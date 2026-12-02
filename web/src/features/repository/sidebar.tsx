import { useRef, useState } from "react";
import { Settings } from "lucide-react";
import { Box, VStack, styled } from "styled-system/jsx";
import { Button, Text } from "../../components/ui";
import { ConfirmDeleteDialog } from "../../components/confirm-delete-dialog";
import { ErrorAlert } from "../../components/error-alert";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { useSession } from "../../lib/session";
import type { RepoInfo } from "../../lib/types";
import { m } from "../../paraglide/messages";
import { RepositoryContextMenu, useDismissOnMove } from "./repository-context-menu";
import {
  AddRepositoryButton,
  menuPosition,
  RepositoryButton,
  repositoryName,
  useRepositories,
  useRepositoryRemoval,
} from "./repository-button";
import { SidebarResizer, useSidebarWidth } from "./sidebar-resizer";

/**
 * Lists the repositories enbu knows on this device and switches between them,
 * with the way to the settings at the bottom. While the settings are open,
 * picking a repository, the current one included, closes them.
 */
export function Sidebar({
  settingsOpen = false,
  onOpenSettings = () => {},
  onCloseSettings = () => {},
}: {
  settingsOpen?: boolean;
  onOpenSettings?: () => void;
  onCloseSettings?: () => void;
}) {
  const { repo, setRepo } = useSession();
  const { visibleWidth, maxVisibleWidth, resize } = useSidebarWidth();
  const sidebar = useRef<HTMLElement>(null);
  const activePath = repo?.path ?? "";
  const [error, setError] = useState<DisplayError | null>(null);
  const { repos, setRepos, load: loadRepos } = useRepositories(activePath, setError);
  const {
    removing: removingRepository,
    pending: repositoryPendingRemoval,
    setPending: setRepositoryPendingRemoval,
    confirm: confirmRemoval,
  } = useRepositoryRemoval({ activePath, setRepos, reload: loadRepos, setRepo, onError: setError });
  const removeTriggerRef = useRef<HTMLElement>(null);
  const [contextMenu, setContextMenu] = useState<{
    id: number;
    repo: RepoInfo;
    x: number;
    y: number;
  } | null>(null);
  const nextContextMenuId = useRef(0);

  useDismissOnMove(contextMenu, setContextMenu);

  async function select(path: string) {
    setError(null);
    try {
      if (path !== activePath) setRepo(await backend.SelectRepository(path));
      if (settingsOpen) onCloseSettings();
    } catch (err) {
      setError(toDisplayError(err));
    }
  }

  return (
    <styled.nav
      aria-label={m.sidebar_navigation()}
      id="repository-sidebar"
      ref={sidebar}
      style={{ width: visibleWidth }}
      h="calc(100vh - 72px)"
      position="sticky"
      top="72px"
      display={{ base: "none", md: "flex" }}
      borderRightWidth="1px"
      borderColor="border.default"
      bg="bg.surface"
      p="3.5"
      flexShrink="0"
      flexDirection="column"
    >
      <SidebarResizer
        sidebar={sidebar}
        visibleWidth={visibleWidth}
        maxVisibleWidth={maxVisibleWidth}
        resize={resize}
      />
      <AddRepositoryButton
        onError={setError}
        onAdded={(next) => {
          setRepo(next);
          if (settingsOpen) onCloseSettings();
        }}
      />
      {error && (
        <Box mt="3">
          <ErrorAlert error={error} onDismiss={() => setError(null)} />
        </Box>
      )}
      {/* Only the list scrolls: adding stays at the top and the settings at the bottom. */}
      <VStack alignItems="stretch" gap="1" mt="3" flex="1" minH="0" overflowY="auto">
        {repos.length === 0 && (
          <Text fontSize="sm" color="fg.muted">
            {m.sidebar_noRepositories()}
          </Text>
        )}
        {repos.map((item) => (
          <RepositoryButton
            key={item.path}
            repo={item}
            // The repository in use is also the way back from the settings.
            active={item.path === activePath && !settingsOpen}
            onSelect={() => void select(item.path ?? "")}
            onContextMenu={(event) => {
              removeTriggerRef.current = event.currentTarget;
              setContextMenu({
                id: ++nextContextMenuId.current,
                repo: item,
                ...menuPosition(event),
              });
            }}
          />
        ))}
      </VStack>
      {contextMenu && (
        <RepositoryContextMenu
          key={contextMenu.id}
          x={contextMenu.x}
          y={contextMenu.y}
          removing={removingRepository}
          returnFocusRef={removeTriggerRef}
          onDismiss={() => setContextMenu(null)}
          onRemove={() => {
            setRepositoryPendingRemoval(contextMenu.repo);
            setContextMenu(null);
          }}
        />
      )}
      <ConfirmDeleteDialog
        open={repositoryPendingRemoval != null}
        title={m.sidebar_removeConfirm({
          repository: repositoryPendingRemoval ? repositoryName(repositoryPendingRemoval) : "",
        })}
        cancelLabel={m.config_cancel()}
        confirmLabel={m.sidebar_remove()}
        loading={removingRepository}
        triggerRef={removeTriggerRef}
        onClose={() => setRepositoryPendingRemoval(null)}
        onConfirm={confirmRemoval}
      />
      <Button
        mt="3"
        flexShrink="0"
        size="sm"
        variant="ghost"
        w="full"
        justifyContent="start"
        color="fg.default"
        aria-current={settingsOpen ? "page" : undefined}
        bg={settingsOpen ? "accent.subtle" : undefined}
        onClick={onOpenSettings}
      >
        <Settings size={16} aria-hidden="true" />
        {m.settings_title()}
      </Button>
    </styled.nav>
  );
}
