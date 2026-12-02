import { useCallback, useEffect, useState, type MouseEvent } from "react";
import { Plus } from "lucide-react";
import { styled } from "styled-system/jsx";
import { Button, Text } from "../../components/ui";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import type { RepoInfo } from "../../lib/types";
import { m } from "../../paraglide/messages";

/** How the sidebar names a repository: owner/repo, or its folder without a GitHub remote. */
export function repositoryName(repo: RepoInfo): string {
  return repo.owner ? `${repo.owner}/${repo.repo}` : (repo.path ?? "");
}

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

/** Opens the folder picker and selects the repository picked; a cancelled picker changes nothing. */
export function AddRepositoryButton({
  onAdded,
  onError,
}: {
  onAdded: (repo: RepoInfo) => void;
  onError: (error: DisplayError | null) => void;
}) {
  const [loading, setLoading] = useState(false);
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
      onClick={async () => {
        setLoading(true);
        onError(null);
        try {
          const next = await backend.BrowseRepository();
          if (next.path) onAdded(next);
        } catch (err) {
          onError(toDisplayError(err));
        } finally {
          setLoading(false);
        }
      }}
    >
      <Plus size={16} aria-hidden="true" />
      {m.sidebar_addRepository()}
    </Button>
  );
}

/** The repositories enbu knows on this device, each listed once, loaded again when the active one changes. */
export function useRepositories(activePath: string, onError: (error: DisplayError) => void) {
  const [repos, setRepos] = useState<RepoInfo[]>([]);
  const load = useCallback(async () => {
    try {
      const list = await backend.ListRepositories();
      const seen = new Set<string>();
      setRepos(
        list.filter((item) => {
          const key = pathKey(item.path);
          if (seen.has(key)) return false;
          seen.add(key);
          return true;
        }),
      );
    } catch (err) {
      onError(toDisplayError(err));
    }
  }, [onError]);
  // Selecting or adding a repository changes the active path and the list.
  useEffect(() => {
    void load();
  }, [load, activePath]);
  return { repos, setRepos, load };
}

// The backend gives every repository one canonical path (letter case on
// Windows, Unicode normalization on macOS), so paths compare as they are.
// Folding case here would merge two repositories on Linux.
export function pathKey(path = "") {
  return path;
}

/**
 * Forgets a repository after the person confirms; removing the active one
 * selects whatever the backend falls back to.
 */
export function useRepositoryRemoval({
  activePath,
  setRepos,
  reload,
  setRepo,
  onError,
}: {
  activePath: string;
  setRepos: (update: (current: RepoInfo[]) => RepoInfo[]) => void;
  reload: () => Promise<void>;
  setRepo: (repo: RepoInfo) => void;
  onError: (error: DisplayError | null) => void;
}) {
  const [removing, setRemoving] = useState(false);
  const [pending, setPending] = useState<RepoInfo | null>(null);
  async function confirm() {
    if (!pending) return;
    const removedPath = pending.path ?? "";
    setRemoving(true);
    onError(null);
    try {
      await backend.RemoveRepository(removedPath);
      setRepos((current) => current.filter((item) => pathKey(item.path) !== pathKey(removedPath)));
      setPending(null);
      if (pathKey(removedPath) === pathKey(activePath)) {
        setRepo(await backend.GetRepoStatus());
      }
      await reload();
    } catch (err) {
      setPending(null);
      onError(toDisplayError(err));
    } finally {
      setRemoving(false);
    }
  }
  return { removing, pending, setPending, confirm };
}
