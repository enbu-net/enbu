import type { HTMLAttributes, ReactNode } from "react";
import { Box, HStack } from "styled-system/jsx";
import { Spinner, Text } from "./ui";
import { m } from "../paraglide/messages";

type DataAttributes = { [key: `data-${string}`]: string | undefined };

/** A bordered, rounded list of rows, the shape every list of the dashboard takes. */
export function List({ children, ...attributes }: { children: ReactNode } & DataAttributes) {
  return (
    <Box
      {...attributes}
      overflow="hidden"
      borderWidth="1px"
      borderColor="border.default"
      borderRadius="xl"
    >
      {children}
    </Box>
  );
}

/** One row of a List: what it is on the left, what can be done with it on the right. */
export function ListRow({
  children,
  ...attributes
}: { children: ReactNode } & Pick<HTMLAttributes<HTMLDivElement>, "aria-current"> &
  DataAttributes) {
  return (
    <HStack
      {...attributes}
      justify="space-between"
      gap="3"
      px="4"
      py="3"
      borderBottomWidth="1px"
      borderColor="border.default"
      _last={{ borderBottomWidth: "0" }}
    >
      {children}
    </HStack>
  );
}

/** Stands in for a list while it loads. */
export function LoadingStatus() {
  return (
    <HStack role="status" py="8" justify="center">
      <Spinner size="sm" aria-hidden="true" />
      <Text color="fg.muted">{m.common_loading()}</Text>
    </HStack>
  );
}
