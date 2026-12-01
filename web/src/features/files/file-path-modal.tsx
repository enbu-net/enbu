import { useId, useRef, useState } from "react";
import { X } from "lucide-react";
import { Flex, HStack, styled } from "styled-system/jsx";
import { Button, Heading, Input, Text } from "../../components/ui";
import { ModalDialog } from "../../components/modal-dialog";
import { m } from "../../paraglide/messages";

/** Asks where the team's pulls save a chosen file. */
export function FilePathModal({
  initial,
  loading,
  triggerRef,
  onClose,
  onAdd,
}: {
  initial: string;
  loading: boolean;
  triggerRef: React.RefObject<HTMLElement | null>;
  onClose: () => void;
  onAdd: (path: string) => void | Promise<void>;
}) {
  const [path, setPath] = useState(initial);
  const titleId = useId();
  const inputId = useId();
  const helpId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  return (
    <ModalDialog
      labelledBy={titleId}
      dismissible={!loading}
      initialFocusRef={inputRef}
      returnFocusRef={triggerRef}
      onClose={onClose}
    >
      <Flex justify="space-between" align="start" gap="4" mb="5">
        <Heading id={titleId} size="lg" fontWeight="extrabold">
          {m.files_addTitle()}
        </Heading>
        <Button
          type="button"
          variant="ghost"
          w="32px"
          h="32px"
          p="0"
          aria-label={m.config_cancel()}
          disabled={loading}
          onClick={onClose}
        >
          <X size={16} aria-hidden="true" />
        </Button>
      </Flex>
      {/* A form, so Enter submits natively, which an IME's confirming Enter does not. */}
      <styled.form
        onSubmit={(event) => {
          event.preventDefault();
          if (path.trim() && !loading) void onAdd(path.trim());
        }}
      >
        <styled.label htmlFor={inputId} display="block" mb="2" fontSize="sm" fontWeight="semibold">
          {m.files_addPath()}
        </styled.label>
        <Input
          ref={inputRef}
          id={inputId}
          value={path}
          spellCheck={false}
          autoComplete="off"
          aria-describedby={helpId}
          disabled={loading}
          onChange={(event) => setPath(event.target.value)}
        />
        <Text id={helpId} fontSize="sm" color="fg.muted" mt="2">
          {m.files_addPathHelp()}
        </Text>
        <HStack justify="end" gap="2" mt="5">
          <Button type="button" variant="ghost" disabled={loading} onClick={onClose}>
            {m.config_cancel()}
          </Button>
          <Button type="submit" colorPalette="accent" loading={loading} disabled={!path.trim()}>
            {m.files_addConfirm()}
          </Button>
        </HStack>
      </styled.form>
    </ModalDialog>
  );
}
