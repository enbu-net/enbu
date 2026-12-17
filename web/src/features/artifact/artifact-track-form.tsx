import { useState } from "react";
import { Flex, styled } from "styled-system/jsx";
import { Button, Input } from "../../components/ui";
import { m } from "../../paraglide/messages";
import type { ArtifactsView } from "./use-artifacts";

export function ArtifactTrackForm({ busy, track }: Pick<ArtifactsView, "busy" | "track">) {
  const [file, setFile] = useState("");
  const [selected, setSelected] = useState<boolean>();
  const dotenv = selected ?? /^\.env(?:\.|$)/i.test(file.split(/[\\/]/).at(-1) ?? "");
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        if (busy || !file) return;
        void track(file, dotenv).then((error) => {
          if (!error) {
            setFile("");
            setSelected(undefined);
          }
          return error;
        });
      }}
    >
      <Flex gap="2" alignItems="center" flexWrap="wrap">
        <Input
          aria-label={m.artifact_path()}
          placeholder={m.artifact_path()}
          value={file}
          disabled={busy}
          onChange={(event) => setFile(event.target.value)}
        />
        <styled.label display="inline-flex" alignItems="center" gap="2">
          <input
            type="checkbox"
            checked={dotenv}
            disabled={busy}
            onChange={(event) => setSelected(event.target.checked)}
          />
          {m.dotenv_track()}
        </styled.label>
        <Button type="submit" disabled={busy || !file}>
          {m.artifact_add()}
        </Button>
      </Flex>
    </form>
  );
}
