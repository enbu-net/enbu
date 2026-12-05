import { useRef, useState } from "react";
import { Check, Copy, Eye, EyeOff, Save, Trash2 } from "lucide-react";
import { Box, HStack, styled } from "styled-system/jsx";
import { Button, Input, Textarea } from "../../components/ui";
import { ConfirmDeleteDialog } from "../../components/confirm-delete-dialog";
import { copySecret } from "../../lib/clipboard";
import { m } from "../../paraglide/messages";
import { CopyStatus } from "./copy-status";
import { useCopied } from "./use-copied";
import { textareaValue } from "./secret-draft";
import { useSecretDraft } from "./use-secret-draft";

export function SecretRow({
  secretKey,
  secretValue,
  onEdit,
  onDelete,
  deleteLabel,
}: {
  secretKey: string;
  secretValue: string;
  onEdit: (val: string) => Promise<void>;
  onDelete: () => Promise<void>;
  deleteLabel: string;
}) {
  const [visible, setVisible] = useState(false);
  const { copied, showCopied } = useCopied<"key" | "value">(secretValue);
  const [deleting, setDeleting] = useState(false);
  const [saving, setSaving] = useState(false);
  const [deleteConfirmationOpen, setDeleteConfirmationOpen] = useState(false);
  const draft = useSecretDraft(secretValue);
  const deleteTriggerRef = useRef<HTMLButtonElement>(null);

  async function saveValue() {
    if (saving || draft.value === secretValue) return;
    setSaving(true);
    try {
      await onEdit(draft.value);
    } finally {
      setSaving(false);
    }
  }

  const copyStatus = copied === "key" ? m.dashboard_keyCopied() : m.dashboard_valueCopied();

  return (
    <styled.form
      data-secret-value-row=""
      onSubmit={(event) => {
        event.preventDefault();
        void saveValue();
      }}
      minH="62px"
      display="grid"
      gridTemplateColumns={{
        base: "minmax(0,1fr) auto",
        lg: "minmax(160px,.8fr) minmax(220px,1.2fr) auto",
      }}
      alignItems="center"
      gap="3"
      px="4"
      py="3"
      borderBottomWidth="1px"
      borderColor="border.default"
      _last={{ borderBottomWidth: "0" }}
      _hover={{ bg: "bg.muted" }}
    >
      <HStack
        minW="0"
        gap="1"
        gridColumn={{ base: "1", lg: "auto" }}
        gridRow={{ base: "1", lg: "auto" }}
      >
        <SecretKeyButton
          secretKey={secretKey}
          copied={copied === "key"}
          onCopy={async () => {
            await navigator.clipboard.writeText(secretKey);
            showCopied("key");
          }}
        />
      </HStack>
      <SecretValueField
        draft={draft}
        visible={visible}
        saving={saving}
        label={`${m.dashboard_value()}: ${secretKey}`}
        copied={copied === "value"}
        onCopy={async () => {
          await copySecret(draft.value);
          showCopied("value");
        }}
      />
      <HStack gap="1" gridColumn={{ base: "2", lg: "auto" }} gridRow={{ base: "1", lg: "auto" }}>
        {draft.value !== secretValue && (
          <Button
            type="submit"
            variant="ghost"
            w="34px"
            h="34px"
            p={0}
            color="accent.text"
            aria-label={m.dashboard_save()}
            title={m.dashboard_save()}
            loading={saving}
          >
            <Save size={16} />
          </Button>
        )}
        <Button
          variant="ghost"
          w="34px"
          h="34px"
          p={0}
          color="fg.muted"
          aria-label={visible ? m.dashboard_hideValue() : m.dashboard_showValue()}
          onClick={() => {
            draft.restartHistory();
            setVisible((v) => !v);
          }}
        >
          {visible ? <EyeOff size={16} /> : <Eye size={16} />}
        </Button>
        <Button
          ref={deleteTriggerRef}
          variant="ghost"
          w="34px"
          h="34px"
          p={0}
          color="fg.muted"
          aria-label={deleteLabel}
          title={deleteLabel}
          disabled={deleting}
          onClick={() => setDeleteConfirmationOpen(true)}
        >
          <Trash2 size={15} />
        </Button>
      </HStack>
      <CopyStatus message={copied && copyStatus} />
      <ConfirmDeleteDialog
        open={deleteConfirmationOpen}
        title={m.dashboard_deleteSecretConfirm({ key: secretKey })}
        cancelLabel={m.config_cancel()}
        confirmLabel={deleteLabel}
        loading={deleting}
        triggerRef={deleteTriggerRef}
        onClose={() => setDeleteConfirmationOpen(false)}
        onConfirm={async () => {
          setDeleting(true);
          try {
            await onDelete();
            setDeleteConfirmationOpen(false);
          } finally {
            setDeleting(false);
          }
        }}
      />
    </styled.form>
  );
}

/** The value: masked, or in a textarea while shown; the copy button copies the draft. */
function SecretValueField({
  draft,
  visible,
  saving,
  label,
  copied,
  onCopy,
}: {
  draft: ReturnType<typeof useSecretDraft>;
  visible: boolean;
  saving: boolean;
  label: string;
  copied: boolean;
  onCopy: () => void;
}) {
  const multiline = /[\r\n]/.test(draft.value);

  return (
    <Box
      position="relative"
      gridColumn={{ base: "1 / -1", lg: "auto" }}
      gridRow={{ base: "2", lg: "auto" }}
    >
      {visible ? (
        <Textarea
          aria-label={label}
          value={textareaValue(draft.value)}
          disabled={saving}
          rows={multiline ? 4 : 1}
          w="full"
          minH="38px"
          px="3"
          py="2"
          pr="10"
          resize="vertical"
          fontSize="sm"
          bg="bg.surface"
          borderWidth="1px"
          borderRadius="md"
          onChange={draft.editTextarea}
        />
      ) : (
        <Input
          aria-label={label}
          value={multiline ? "********" : draft.value}
          disabled={saving}
          type="password"
          readOnly={multiline}
          h="auto"
          minH="38px"
          pr="10"
          borderRadius="md"
          onChange={(event) => draft.setValue(event.target.value)}
          onKeyDown={(e) => {
            // WebKit may report isComposing=false on the Enter that commits an IME candidate.
            // Safari reports an IME's confirming Enter only through keyCode 229.
            // oxlint-disable-next-line typescript/no-deprecated -- no replacement covers Safari
            if (e.key === "Enter" && (e.nativeEvent.isComposing || e.keyCode === 229)) {
              e.preventDefault();
            }
          }}
        />
      )}
      <Button
        type="button"
        variant="ghost"
        position="absolute"
        right="1"
        top="50%"
        transform="translateY(-50%)"
        w="30px"
        h="30px"
        p={0}
        color={copied ? "status.success" : "fg.muted"}
        aria-label={m.dashboard_copyValue()}
        title={copied ? m.dashboard_valueCopied() : m.dashboard_copyValue()}
        onClick={onCopy}
      >
        {copied ? <Check size={16} aria-hidden="true" /> : <Copy size={16} aria-hidden="true" />}
      </Button>
    </Box>
  );
}

/** The key, which copies itself when pressed. */
function SecretKeyButton({
  secretKey,
  copied,
  onCopy,
}: {
  secretKey: string;
  copied: boolean;
  onCopy: () => void;
}) {
  return (
    <styled.button
      type="button"
      minW="0"
      maxW="full"
      overflow="hidden"
      textOverflow="ellipsis"
      whiteSpace="nowrap"
      textAlign="left"
      fontFamily="mono"
      fontSize="sm"
      fontWeight="bold"
      color={copied ? "status.success" : "fg.default"}
      cursor="pointer"
      _hover={{ textDecoration: "underline" }}
      aria-label={`${m.dashboard_copyKey()}: ${secretKey}`}
      title={copied ? m.dashboard_keyCopied() : m.dashboard_copyKey()}
      onClick={onCopy}
    >
      {secretKey}
    </styled.button>
  );
}
