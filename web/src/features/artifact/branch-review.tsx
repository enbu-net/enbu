import { useState } from "react";
import { Box, Flex, VStack, styled } from "styled-system/jsx";
import { Button, Heading, Text } from "../../components/ui";
import type { ArtifactBranch } from "../../lib/types";
import { m } from "../../paraglide/messages";
import { compareBranches } from "./review";

type BranchProps = {
  branches: ArtifactBranch[];
  busy: boolean;
  resolve: (selected: string, heads: string[]) => Promise<unknown>;
};

function BranchDetails({
  branch,
  common,
}: {
  branch: ArtifactBranch;
  common: ReturnType<typeof compareBranches>;
}) {
  return (
    <VStack alignItems="stretch" gap="2" overflowWrap="anywhere">
      <Text fontFamily="mono" fontSize="xs">
        {branch.head}
      </Text>
      <Text fontWeight="semibold">{m.artifact_members({ count: branch.members.length })}</Text>
      {branch.members.map((device) => (
        <Text key={device} fontSize="sm">
          {!common.member(device) && <strong>{m.artifact_differs()} </strong>}
          {device}
        </Text>
      ))}
      <Text fontWeight="semibold">{m.artifact_bindings({ count: branch.bindings.length })}</Text>
      {branch.bindings.map(({ device, role, scope }) => {
        const key = JSON.stringify([device, role, scope]);
        return (
          <Text key={key} fontSize="sm">
            {!common.binding(key) && <strong>{m.artifact_differs()} </strong>}
            {m.artifact_binding({ device, role, scope: scope ?? m.artifact_everyScope() })}
          </Text>
        );
      })}
      <Text fontWeight="semibold">{m.artifact_grants({ count: branch.grants.length })}</Text>
      {branch.grants.map((grant) => (
        <Text key={grant} fontSize="sm">
          {!common.grant(grant) && <strong>{m.artifact_differs()} </strong>}
          {grant}
        </Text>
      ))}
      <details>
        <styled.summary cursor="pointer">
          {common.policy ? m.artifact_samePolicy() : m.artifact_differentPolicy()}
        </styled.summary>
        <styled.pre fontSize="sm" whiteSpace="pre-wrap" overflowWrap="anywhere">
          {branch.policy}
        </styled.pre>
      </details>
    </VStack>
  );
}

export function BranchReview({ branches, busy, resolve }: BranchProps) {
  const [chosen, choose] = useState("");
  const [reviewed, review] = useState<string[]>([]);
  const common = compareBranches(branches);
  const heads = branches.map((branch) => branch.head);
  const ready =
    heads.length > 1 && heads.includes(chosen) && heads.every((head) => reviewed.includes(head));
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        if (!busy && ready) void resolve(chosen, heads);
      }}
    >
      <VStack gap="4" alignItems="stretch">
        <Heading as="h2">{m.artifact_forkTitle()}</Heading>
        <Text>{m.artifact_forkHelp()}</Text>
        <Flex gap="4" flexWrap="wrap" alignItems="stretch">
          {branches.map((branch, index) => (
            <Box key={branch.head} flex="1 1 20rem" minW="0">
              <styled.fieldset disabled={busy} p="3" borderWidth="1px" rounded="md" minW="0">
                <legend>{m.artifact_branch({ number: index + 1 })}</legend>
                <BranchDetails branch={branch} common={common} />
                <VStack mt="4" alignItems="start">
                  <styled.label display="flex" gap="2" htmlFor={`checkbox-${branch.head}`}>
                    <input
                      id={`checkbox-${branch.head}`}
                      type="checkbox"
                      checked={reviewed.includes(branch.head)}
                      onChange={(event) => {
                        const checked = event.target.checked;
                        review((previous) =>
                          checked
                            ? [...previous, branch.head]
                            : previous.filter((head) => head !== branch.head),
                        );
                      }}
                    />
                    {m.artifact_reviewed({ number: index + 1 })}
                  </styled.label>
                  <styled.label display="flex" gap="2" htmlFor={`radio-${branch.head}`}>
                    <input
                      id={`radio-${branch.head}`}
                      type="radio"
                      name="branch"
                      checked={chosen === branch.head}
                      onChange={() => choose(branch.head)}
                    />
                    {m.artifact_choose({ number: index + 1 })}
                  </styled.label>
                </VStack>
              </styled.fieldset>
            </Box>
          ))}
        </Flex>
        <Button type="submit" disabled={busy || !ready}>
          {m.artifact_confirmBranch()}
        </Button>
      </VStack>
    </form>
  );
}
