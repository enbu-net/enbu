import { useState, type MouseEvent } from "react";
import { Plus } from "lucide-react";
import { styled } from "styled-system/jsx";
import { Button, Text } from "../../components/ui";
import { backend } from "../../lib/backend";
import type { RepoInfo } from "../../lib/types";
import { useAction } from "../../lib/use-action";
import { useQuery } from "../../lib/use-query";
import { repositoryName, uniqueRepositories } from "./repository-list";
import { m } from "../../paraglide/messages";

/** Where a context menu opens: at the pointer, or under the button from the keyboard. */
export function menuPosition(event: MouseEvent<HTMLElement>): { x: number; y: number } {
  // The context menu key and Shift+F10 report no pointer position.
  const rect = event.currentTarget.getBoundingClientRect();
  const keyboard = event.clientX === 0 && event.clientY === 0;
  const x = keyboard ? rect.left + 16 : event.clientX;
  const y = keyboard ? rect.bottom : event.clientY;
  return {
    x: Math.max(8, Math.min(x, window.innerWidth - 180)),
    y: Math.max(8, Math.min(y, window.innerHeight - 56)),
  };
}

/** One repository of the sidebar; the active one is the current page. */
export function RepositoryButton({
  repo,
  active,
  onSelect,
  onContextMenu,
}: {
  repo: RepoInfo;
  active: boolean;
  onSelect: () => void;
  onContextMenu: (event: MouseEvent<HTMLButtonElement>) => void;
}) {
  return (
    <styled.button
      type="button"
      data-repository-path={repo.path}
      aria-current={active ? "true" : undefined}
      display="flex"
      alignItems="center"
      w="full"
      textAlign="start"
      px="2"
      py="9px"
      borderRadius="lg"
      borderWidth="1px"
      borderColor={active ? "accent.border" : "transparent"}
      bg={active ? "accent.subtle" : undefined}
      color="fg.default"
      _hover={{ bg: active ? "accent.subtle" : "bg.muted" }}
      _focusVisible={{
        outline: "2px solid",
        outlineColor: "accent.default",
        outlineOffset: "2px",
      }}
      cursor={active ? "default" : "pointer"}
      title={repo.path}
      onContextMenu={(event) => {
        event.preventDefault();
        onContextMenu(event);
      }}
      onClick={() => {
        if (!active) onSelect();
      }}
    >
      <Text
        minW="0"
        flex="1"
        direction="rtl"
        textAlign="left"
        fontSize="sm"
        fontWeight={active ? "semibold" : "normal"}
        truncate
      >
        <span dir="ltr">{repositoryName(repo)}</span>
      </Text>
    </styled.button>
  );
}

/** Opens the folder picker; the sidebar selects the repository picked. */
export function AddRepositoryButton({
  loading,
  onClick,
}: {
  loading: boolean;
  onClick: () => void;
}) {
  return (
    <Button
      size="sm"
      variant="outline"
      w="full"
      flexShrink="0"
      borderColor="border.default"
      color="fg.default"
      fontWeight="semibold"
      loading={loading}
      onClick={onClick}
    >
      <Plus size={16} aria-hidden="true" />
      {m.sidebar_addRepository()}
    </Button>
  );
}

/** The repositories enbu knows on this device, loaded again when the active one changes. */
export function useRepositories(activePath: string) {
  return useQuery(`repositories:${activePath}`, async () =>
    uniqueRepositories(await backend.ListRepositories()),
  );
}

/**
 * Forgets a repository after the person confirms; removing the active one
 * selects whatever the backend falls back to.
 */
export function useRepositoryRemoval({
  activePath,
  reload,
  setRepo,
}: {
  activePath: string;
  reload: () => Promise<void>;
  setRepo: (repo: RepoInfo) => void;
}) {
  const action = useAction();
  const [pending, setPending] = useState<RepoInfo | null>(null);
  async function confirm() {
    if (!pending) return;
    const removedPath = pending.path ?? "";
    setPending(null);
    await action.run(async () => {
      await backend.RemoveRepository(removedPath);
      if (removedPath === activePath) setRepo(await backend.GetRepoStatus());
      await reload();
    });
  }
  return { ...action, pending, setPending, confirm };
}
