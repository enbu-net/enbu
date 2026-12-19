import { useState } from "react";
import { VStack, styled } from "styled-system/jsx";
import { CopyField } from "../../components/copy-field";
import { Button, Heading, Input, Text, Textarea } from "../../components/ui";
import { ErrorAlert } from "../../components/error-alert";
import { toDisplayError, type DisplayError } from "../../lib/app-error";
import type { ArtifactEnrollmentDetails, ArtifactJoinRequest } from "../../lib/types";
import { m } from "../../paraglide/messages";

function EnrollmentReview({ review }: { review: ArtifactEnrollmentDetails }) {
  if (!review.comparison_code || !review.expires_at) {
    return <Text>{m.artifact_legacyEnrollment()}</Text>;
  }
  return (
    <VStack alignItems="stretch" gap="1">
      <Text>{m.artifact_enrollmentExpires({ time: review.expires_at })}</Text>
      <CopyField label={m.artifact_enrollmentCode()} value={review.comparison_code} />
      <Text>{m.artifact_compareEnrollment()}</Text>
    </VStack>
  );
}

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
          <EnrollmentReview review={request.review} />
          <styled.label htmlFor="artifact-document">{m.artifact_document()}</styled.label>
          <Textarea
            id="artifact-document"
            rows={4}
            readOnly
            value={request.request}
            onFocus={(event) => event.target.select()}
          />
          <Text role="status">{m.artifact_wait()}</Text>
          {enroll && (
            <Button variant="outline" onClick={() => void enroll()}>
              {m.artifact_reissueEnrollment()}
            </Button>
          )}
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

type ApprovalActions = {
  busy: boolean;
  inspect: (document: string) => Promise<ArtifactEnrollmentDetails>;
  admit: (document: string, device: string) => Promise<DisplayError | null>;
};

export function ApproveDevice({ available, ...actions }: ApprovalActions & { available: boolean }) {
  // The workspace may no longer be readable after a successful approval.
  const [approved, setApproved] = useState("");
  return (
    <>
      {approved && (
        <Text role="status" overflowWrap="anywhere">
          {m.artifact_approved({ device: approved })}
        </Text>
      )}
      {available && <ApprovalForm {...actions} onApproved={setApproved} />}
    </>
  );
}

function ApprovalForm({
  busy,
  inspect,
  admit,
  onApproved,
}: ApprovalActions & { onApproved: (device: string) => void }) {
  const [request, setRequest] = useState("");
  const [device, setDevice] = useState("");
  const [review, setReview] = useState<ArtifactEnrollmentDetails>();
  const [reviewError, setReviewError] = useState<DisplayError | null>(null);
  const [reviewing, setReviewing] = useState(false);
  const disabled = busy || reviewing;
  const ready = !disabled && review !== undefined && device.trim() !== "";

  async function preview() {
    setReviewing(true);
    setReviewError(null);
    try {
      setReview(await inspect(request.trim()));
    } catch (err) {
      setReview(undefined);
      setReviewError(toDisplayError(err));
    } finally {
      setReviewing(false);
    }
  }
  async function approve() {
    const expected = device.trim();
    const error = await admit(request.trim(), expected);
    if (error) return;
    onApproved(expected);
    setRequest("");
    setDevice("");
    setReview(undefined);
  }
  return (
    <details>
      <styled.summary cursor="pointer">{m.artifact_membership()}</styled.summary>
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (ready) void approve();
        }}
        onChange={() => onApproved("")}
      >
        <VStack gap="2" mt="3" alignItems="stretch">
          <Text>{m.artifact_shareDescriptor()}</Text>
          <styled.label htmlFor="artifact-request">{m.artifact_document()}</styled.label>
          <Textarea
            id="artifact-request"
            rows={3}
            required
            disabled={disabled}
            value={request}
            onChange={(event) => {
              setRequest(event.target.value);
              setReview(undefined);
              setReviewError(null);
            }}
          />
          <Button
            type="button"
            variant="outline"
            disabled={disabled || !request.trim()}
            onClick={() => void preview()}
          >
            {m.artifact_inspectEnrollment()}
          </Button>
          {reviewError && <ErrorAlert error={reviewError} />}
          {review && <EnrollmentReview review={review} />}
          <styled.label htmlFor="artifact-device">{m.artifact_verifiedDevice()}</styled.label>
          <Input
            id="artifact-device"
            required
            disabled={disabled}
            value={device}
            autoComplete="off"
            onChange={(event) => setDevice(event.target.value)}
          />
          <Text>{m.artifact_approveHelp()}</Text>
          <Button type="submit" disabled={!ready}>
            {m.artifact_approve()}
          </Button>
        </VStack>
      </form>
    </details>
  );
}
