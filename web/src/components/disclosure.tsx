import { useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { Box, styled } from "styled-system/jsx";
import { Text } from "./ui";

/**
 * A section that stays closed until the person opens it: a native
 * `<details>`, whose content mounts only while open so closed sections load
 * nothing.
 */
export function Disclosure({
  summary,
  hint,
  children,
}: {
  summary: string;
  hint?: string;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  return (
    <styled.details
      mt="8"
      pt="5"
      borderTopWidth="1px"
      borderColor="border.default"
      onToggle={(event) => setOpen(event.currentTarget.open)}
      css={{ "&[open] > summary svg": { transform: "rotate(90deg)" } }}
    >
      <styled.summary
        display="flex"
        alignItems="center"
        gap="2"
        cursor="pointer"
        fontWeight="semibold"
        color="fg.default"
        listStyle="none"
        css={{ "&::-webkit-details-marker": { display: "none" } }}
      >
        <ChevronRight size={16} aria-hidden="true" />
        {summary}
      </styled.summary>
      {hint && (
        <Text fontSize="sm" color="fg.muted" mt="1" ms="6">
          {hint}
        </Text>
      )}
      {open && <Box mt="4">{children}</Box>}
    </styled.details>
  );
}
