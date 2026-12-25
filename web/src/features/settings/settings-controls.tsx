import { useState, type ReactNode } from "react";
import { Box, Flex, styled } from "styled-system/jsx";
import { Input, Text } from "../../components/ui";

export function Row({
  label,
  hint,
  children,
}: {
  label: ReactNode;
  hint?: string;
  children: ReactNode;
}) {
  return (
    <Flex
      align="center"
      justify="space-between"
      gap="4"
      px="3.5"
      py="3"
      borderTopWidth="1px"
      borderColor="border.default"
      _first={{ borderTopWidth: "0" }}
      flexWrap="wrap"
    >
      <Box minW="0">
        {label}
        {hint && (
          <Text fontSize="xs" color="fg.muted">
            {hint}
          </Text>
        )}
      </Box>
      {children}
    </Flex>
  );
}

export function Card({ children }: { children: ReactNode }) {
  return (
    <Box borderWidth="1px" borderColor="border.default" borderRadius="lg" bg="bg.surface">
      {children}
    </Box>
  );
}

/**
 * A number field that saves a whole number within range as it is typed, and
 * shows the saved value again when it loses focus with anything else.
 */
export function NumberSetting({
  id,
  value,
  range,
  onCommit,
}: {
  id: string;
  value: number;
  range: { min: number; max: number };
  onCommit: (value: number) => void;
}) {
  // What the person typed, until the setting changes from elsewhere.
  const [typed, setTyped] = useState<string | null>(null);
  const text = typed ?? String(value);
  const commit = (next: string) => {
    const number = Number(next);
    if (
      next.trim() !== "" &&
      Number.isInteger(number) &&
      number >= range.min &&
      number <= range.max
    )
      onCommit(number);
  };
  return (
    <Input
      id={id}
      type="number"
      inputMode="numeric"
      min={range.min}
      max={range.max}
      step={1}
      value={text}
      w="96px"
      h="auto"
      minH="34px"
      onChange={(event) => {
        setTyped(event.target.value);
        commit(event.target.value);
      }}
      onBlur={() => setTyped(null)}
    />
  );
}

export function Label({ htmlFor, children }: { htmlFor: string; children: ReactNode }) {
  return (
    <styled.label htmlFor={htmlFor} fontSize="sm" fontWeight="medium">
      {children}
    </styled.label>
  );
}
