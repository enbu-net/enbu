import { useState } from "react";
import { VStack, styled } from "styled-system/jsx";
import { CopyField } from "../../components/copy-field";
import { Button, Heading, Input, Text, Textarea } from "../../components/ui";
import type { DisplayError } from "../../lib/app-error";
import type { ArtifactJoinRequest } from "../../lib/types";
import { m } from "../../paraglide/messages";

export function RequestAccess({
  request,
  enroll,
}: {
  request: ArtifactJoinRequest | undefined;
  enroll: (() => Promise<unknown>) | undefined;
}) {
  return (
    <VStack alignItems="stretch" gap="2">
      <Heading as="h2" size="md">
        {m.artifact_requestTitle()}
      </Heading>
      <Text>{m.artifact_requestHelp()}</Text>
      {request ? (
        <>
          <Text>{m.artifact_device()}</Text>
          <CopyField label={m.artifact_device()} value={request.device} />
          <styled.label htmlFor="artifact-document">{m.artifact_document()}</styled.label>
          <Textarea
            id="artifact-document"
            rows={4}
            readOnly
            value={request.request}
            onFocus={(event) => event.target.select()}
          />
          <Text role="status">{m.artifact_wait()}</Text>
        </>
      ) : (
        enroll && (
          <Button variant="outline" onClick={() => void enroll()}>
            {m.artifact_request()}
          </Button>
        )
      )}
    </VStack>
  );
}

export function ApproveDevice({
  busy,
  admit,
}: {
  busy: boolean;
  admit: (document: string, device: string) => Promise<DisplayError | null>;
}) {
  const [request, setRequest] = useState("");
  const [device, setDevice] = useState("");
  const [approved, setApproved] = useState("");
  const ready = !busy && request.trim() !== "" && device.trim() !== "";
  async function approve() {
    const expected = device.trim();
    const error = await admit(request.trim(), expected);
    if (error) return;
    setApproved(expected);
    setRequest("");
    setDevice("");
  }
  return (
    <details>
      <styled.summary cursor="pointer">{m.artifact_membership()}</styled.summary>
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (ready) void approve();
        }}
        onChange={() => setApproved("")}
      >
        <VStack gap="2" mt="3" alignItems="stretch">
          <Text>{m.artifact_shareDescriptor()}</Text>
          <styled.label htmlFor="artifact-request">{m.artifact_document()}</styled.label>
          <Textarea
            id="artifact-request"
            rows={3}
            required
            disabled={busy}
            value={request}
            onChange={(event) => setRequest(event.target.value)}
          />
          <styled.label htmlFor="artifact-device">{m.artifact_verifiedDevice()}</styled.label>
          <Input
            id="artifact-device"
            required
            disabled={busy}
            value={device}
            autoComplete="off"
            onChange={(event) => setDevice(event.target.value)}
          />
          <Text>{m.artifact_approveHelp()}</Text>
          <Button type="submit" disabled={!ready}>
            {m.artifact_approve()}
          </Button>
          {approved && (
            <Text role="status" overflowWrap="anywhere">
              {m.artifact_approved({ device: approved })}
            </Text>
          )}
        </VStack>
      </form>
    </details>
  );
}
