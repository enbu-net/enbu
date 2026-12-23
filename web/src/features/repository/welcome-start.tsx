import { useId, useState, type ReactNode } from "react";
import { FolderOpen, TextCursorInput } from "lucide-react";
import { HStack, VStack, styled } from "styled-system/jsx";
import { Button, Input, Text } from "../../components/ui";
import { m } from "../../paraglide/messages";
import { shortRepositoryName } from "./repository-list";
import { useRecentRepositories } from "./use-repositories";
import { WelcomeSection } from "./walkthrough";

/** A start action: an icon and a label in the accent color, like VS Code's. */
function StartAction({
  icon,
  children,
  disabled,
  onClick,
}: {
  icon: ReactNode;
  children: ReactNode;
  disabled?: boolean;
  onClick: () => void;
}) {
  return (
    <styled.button
      type="button"
      display="inline-flex"
      alignItems="center"
      gap="2"
      py="1"
      color="accent.text"
      cursor="pointer"
      textAlign="start"
      _hover={{ textDecoration: "underline" }}
      _disabled={{ opacity: 0.5, cursor: "not-allowed" }}
      disabled={disabled}
      onClick={onClick}
    >
      {icon}
      {children}
    </styled.button>
  );
}

// The path field appears because the person asked to type a path: take them there.
function focusOnMount(input: HTMLInputElement | null) {
  input?.focus();
}

export function Start({
  opening,
  onBrowse,
  onOpenPath,
}: {
  opening: boolean;
  onBrowse: () => void;
  onOpenPath: (path: string) => Promise<void>;
}) {
  const [typing, setTyping] = useState(false);
  const [path, setPath] = useState("");
  const pathId = useId();

  return (
    <WelcomeSection title={m.welcome_start()}>
      <VStack gap="1" alignItems="start">
        <StartAction
          icon={<FolderOpen size={18} aria-hidden="true" />}
          disabled={opening}
          onClick={onBrowse}
        >
          {m.welcome_openFolder()}
        </StartAction>
        <StartAction
          icon={<TextCursorInput size={18} aria-hidden="true" />}
          onClick={() => setTyping((open) => !open)}
        >
          {m.welcome_enterPath()}
        </StartAction>
      </VStack>
      {typing && (
        // A form, so Enter submits natively, which an IME's confirming Enter does not.
        <styled.form
          mt="3"
          display="flex"
          flexDirection="column"
          gap="2"
          onSubmit={(event) => {
            event.preventDefault();
            if (path.trim()) void onOpenPath(path.trim());
          }}
        >
          <styled.label htmlFor={pathId} fontSize="sm" fontWeight="semibold">
            {m.repo_pathLabel()}
          </styled.label>
          <HStack>
            <Input
              id={pathId}
              value={path}
              onChange={(e) => setPath(e.target.value)}
              placeholder={m.repo_pathPlaceholder()}
              autoComplete="off"
              spellCheck={false}
              ref={focusOnMount}
              borderColor="border.strong"
              borderRadius="md"
            />
            <Button
              type="submit"
              bg="accent.default"
              color="accent.fg"
              fontWeight="semibold"
              flexShrink={0}
              loading={opening}
              disabled={!path.trim()}
            >
              {m.repo_continue()}
            </Button>
          </HStack>
        </styled.form>
      )}
    </WelcomeSection>
  );
}

export function Recent({
  onOpen,
  disabled,
}: {
  onOpen: (path: string) => void;
  disabled: boolean;
}) {
  const repos = useRecentRepositories();
  if (!repos) return null;
  return (
    <WelcomeSection title={m.welcome_recent()}>
      {repos.length === 0 ? (
        <Text fontSize="sm" color="fg.muted">
          {m.welcome_noRecent()}
        </Text>
      ) : (
        <styled.ul display="flex" flexDirection="column" gap="1">
          {repos.map((repo) => (
            <li key={repo.path}>
              <styled.button
                type="button"
                display="flex"
                gap="3"
                alignItems="baseline"
                w="full"
                py="1"
                textAlign="start"
                cursor="pointer"
                disabled={disabled}
                onClick={() => onOpen(repo.path ?? "")}
                _disabled={{ opacity: 0.5, cursor: "not-allowed" }}
                _hover={{ "& > span:first-child": { textDecoration: "underline" } }}
              >
                <styled.span color="accent.text" flexShrink={0}>
                  {shortRepositoryName(repo)}
                </styled.span>
                <styled.span fontSize="sm" color="fg.muted" truncate minW="0">
                  {repo.path}
                </styled.span>
              </styled.button>
            </li>
          ))}
        </styled.ul>
      )}
    </WelcomeSection>
  );
}
