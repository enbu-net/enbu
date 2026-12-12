import { useId, useState } from "react";
import { Flex, VStack, styled } from "styled-system/jsx";
import { ModalDialog } from "../../components/modal-dialog";
import { Button, Heading, Text } from "../../components/ui";
import type { ArtifactRow } from "../../lib/types";
import { m } from "../../paraglide/messages";

type Candidate = ArtifactRow["candidates"][number];

function CandidateDetails({ candidate }: { candidate: Candidate }) {
  const { metadata, commit, size } = candidate;
  return (
    <VStack gap="1" alignItems="stretch" fontSize="sm" overflowWrap="anywhere">
      <Text fontFamily="mono" fontSize="xs">
        {commit}
      </Text>
      {metadata ? (
        <>
          <Text fontWeight="semibold">{metadata.name}</Text>
          <Text>{m.artifact_candidateFile({ size })}</Text>
          <Text>{m.artifact_media({ media: metadata.mediaType })}</Text>
          <Text>{m.artifact_mode({ mode: metadata.mode })}</Text>
          {metadata.tags.length > 0 && (
            <Text>{m.artifact_tags({ tags: JSON.stringify(metadata.tags) })}</Text>
          )}
          {Object.keys(metadata.annotations).length > 0 && (
            <Text>{m.artifact_annotations({ values: JSON.stringify(metadata.annotations) })}</Text>
          )}
        </>
      ) : (
        <Text color="status.danger" fontWeight="semibold">
          {m.artifact_candidateDeleted()}
        </Text>
      )}
    </VStack>
  );
}

export function CandidateReview({
  row,
  busy,
  resolve,
}: {
  row: ArtifactRow;
  busy: boolean;
  resolve: (item: string, chosen: string, reviewed: string[]) => Promise<unknown>;
}) {
  const title = useId();
  const [choice, choose] = useState("");
  const [confirming, confirm] = useState(false);
  const chosen = row.candidates.find((candidate) => candidate.commit === choice);
  async function publish() {
    if (busy || !chosen) return;
    await resolve(
      row.id,
      chosen.commit,
      row.candidates.map((candidate) => candidate.commit),
    );
    confirm(false);
  }
  return (
    <styled.details w="full" minW="0">
      <styled.summary cursor="pointer">
        {m.artifact_compare({ count: row.candidates.length })}
      </styled.summary>
      <VStack gap="3" alignItems="stretch" my="3">
        <Text>{m.artifact_compareHelp()}</Text>
        <Flex flexWrap="wrap" gap="3">
          {row.candidates.map((candidate, index) => {
            const id = title + candidate.commit;
            return (
              <VStack
                key={candidate.commit}
                flex="1 1 18rem"
                minW="0"
                p="3"
                borderWidth="1px"
                rounded="md"
                alignItems="stretch"
              >
                <styled.label htmlFor={id} display="flex" gap="2" fontWeight="semibold">
                  <input
                    id={id}
                    type="radio"
                    name={title}
                    checked={choice === candidate.commit}
                    disabled={busy}
                    onChange={() => choose(candidate.commit)}
                  />
                  {m.artifact_candidate({ number: index + 1 })}
                </styled.label>
                <CandidateDetails candidate={candidate} />
              </VStack>
            );
          })}
        </Flex>
        <Button
          alignSelf="end"
          variant="outline"
          disabled={busy || !chosen}
          onClick={() => confirm(true)}
        >
          {m.artifact_reviewVersion()}
        </Button>
      </VStack>
      {confirming && chosen && (
        <ModalDialog labelledBy={title} dismissible={!busy} onClose={() => confirm(false)}>
          <VStack alignItems="stretch" gap="3" overflowWrap="anywhere">
            <Heading id={title} size="lg">
              {chosen.metadata ? m.artifact_publishQuestion() : m.artifact_deleteQuestion()}
            </Heading>
            <Text>{row.path || row.id}</Text>
            <CandidateDetails candidate={chosen} />
            <Text>{m.artifact_compareHelp()}</Text>
            <Flex gap="2" justify="end" flexWrap="wrap">
              <Button variant="ghost" disabled={busy} onClick={() => confirm(false)}>
                {m.artifact_cancel()}
              </Button>
              <Button loading={busy} onClick={() => void publish()}>
                {chosen.metadata ? m.artifact_publishVersion() : m.artifact_publishDeletion()}
              </Button>
            </Flex>
          </VStack>
        </ModalDialog>
      )}
    </styled.details>
  );
}
