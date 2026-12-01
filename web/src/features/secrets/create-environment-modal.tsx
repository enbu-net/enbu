import { useState, type RefObject } from "react";
import { backend } from "../../lib/backend";
import { useAction } from "../../lib/use-action";
import type { DisplayError } from "../../lib/app-error";
import { EnvironmentNameModal } from "./environment-selector";

/** Creates an environment under the name typed and switches to it. */
export function CreateEnvironmentModal({
  open,
  triggerRef,
  refresh,
  onClose,
  onError,
}: {
  open: boolean;
  triggerRef: RefObject<HTMLElement | null>;
  refresh: () => Promise<void>;
  onClose: () => void;
  onError: (error: DisplayError | null) => void;
}) {
  const [name, setName] = useState("");
  const { busy, run } = useAction();
  function close() {
    setName("");
    onClose();
  }
  return (
    <EnvironmentNameModal
      open={open}
      value={name}
      loading={busy}
      triggerRef={triggerRef}
      onValueChange={setName}
      onClose={() => {
        if (!busy) close();
      }}
      onCreate={async () => {
        const created = name.trim();
        if (!created) return;
        onError(null);
        const failed = await run(async () => {
          await backend.CreateEnvironment(created);
          await backend.SwitchEnvironment(created);
          await refresh();
        });
        if (failed) onError(failed);
        else close();
      }}
    />
  );
}
