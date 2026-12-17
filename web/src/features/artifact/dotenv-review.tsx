import { useId, useState } from "react";
import { Flex, VStack, styled } from "styled-system/jsx";
import { Button, Text } from "../../components/ui";
import type { DotenvEntry } from "../../lib/types";
import { m } from "../../paraglide/messages";
import {
  compareEntries,
  differs,
  resolveEntries,
  type DraftEntry,
  type Side,
} from "./dotenv-draft";

export function DotenvReview({
  draft,
  file,
  onBack,
  onResolve,
}: {
  draft: DotenvEntry[];
  file: DotenvEntry[];
  onBack: () => void;
  onResolve: (entries: DraftEntry[]) => void;
}) {
  const [choices, setChoices] = useState(new Map<number, Side>());
  const pairs = compareEntries(draft, file);
  const differences = pairs.filter(differs);
  const result = resolveEntries(pairs, choices);
  return (
    <form
      onSubmit={(event) => {
        event.preventDefault();
        if (Array.isArray(result)) onResolve(result);
      }}
    >
      <VStack alignItems="stretch" gap="3">
        <Text>{m.dotenv_compareHelp()}</Text>
        {differences.length === 0 && <Text>{m.dotenv_sameEntries()}</Text>}
        {differences.map((pair) => (
          <Difference
            key={pair.id}
            draft={pair.draft}
            file={pair.file}
            choice={choices.get(pair.id)}
            choose={(side) => setChoices((previous) => new Map(previous).set(pair.id, side))}
          />
        ))}
        {result === "duplicate" && <Text role="alert">{m.dotenv_duplicate()}</Text>}
        <Flex gap="2" flexWrap="wrap">
          <Button variant="outline" onClick={onBack}>
            {m.dotenv_keepEditing()}
          </Button>
          <Button type="submit" disabled={!Array.isArray(result)}>
            {m.dotenv_updateDraft()}
          </Button>
        </Flex>
      </VStack>
    </form>
  );
}

function Difference({
  draft,
  file,
  choice,
  choose,
}: {
  draft: DotenvEntry | undefined;
  file: DotenvEntry | undefined;
  choice: Side | undefined;
  choose: (side: Side) => void;
}) {
  const [visible, setVisible] = useState(false);
  const name = useId();
  const key = file?.key ?? draft?.key ?? "";
  function option(side: Side, entry: DotenvEntry | undefined) {
    const id = name + side;
    const label = { key: entry?.key ?? m.dotenv_absent() };
    return (
      <styled.label display="flex" gap="2" htmlFor={id} overflowWrap="anywhere">
        <input
          type="radio"
          name={name}
          id={id}
          checked={choice === side}
          onChange={() => choose(side)}
        />
        {side === "file" ? m.dotenv_fromFile(label) : m.dotenv_fromDraft(label)}
        {visible && entry && (
          <styled.code whiteSpace="pre-wrap">{JSON.stringify(entry.value)}</styled.code>
        )}
      </styled.label>
    );
  }
  return (
    <styled.fieldset minW="0" p="3" borderWidth="1px" rounded="md">
      <styled.legend overflowWrap="anywhere">{key}</styled.legend>
      <VStack alignItems="start" gap="2">
        {option("file", file)}
        {option("draft", draft)}
        <Button variant="outline" onClick={() => setVisible(!visible)}>
          {visible ? m.dotenv_hideDifference({ key }) : m.dotenv_showDifference({ key })}
        </Button>
      </VStack>
    </styled.fieldset>
  );
}
