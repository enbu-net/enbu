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
  readOnly = false,
}: {
  id: string;
  value: number;
  range: { min: number; max: number };
  onCommit: (value: number) => void;
  readOnly?: boolean;
}) {
  // The caller supplies requested values, not delayed acknowledgments.
  // Preserve formatting of our own draft while its requested value matches,
  // but accept a newer independent setting even if focus has not changed.
  const [typed, setTyped] = useState<{ value: number; text: string } | null>(null);
  const text = typed?.value === value ? typed.text : String(value);
  const commit = (next: string) => {
    const number = Number(next);
    const valid =
      next.trim() !== "" && Number.isInteger(number) && number >= range.min && number <= range.max;
    setTyped({ value: valid ? number : value, text: next });
    if (valid) onCommit(number);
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
      readOnly={readOnly}
      cursor={readOnly ? "not-allowed" : "text"}
      w="96px"
      h="auto"
      minH="34px"
      onChange={(event) => {
        if (!readOnly) commit(event.target.value);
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
