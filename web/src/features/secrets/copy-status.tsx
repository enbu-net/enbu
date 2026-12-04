import { styled } from "styled-system/jsx";

/** Says what was copied: to screen readers, and in a toast at the corner. */
export function CopyStatus({ message }: { message: string | null }) {
  return (
    <>
      <styled.span srOnly role="status">
        {message ?? ""}
      </styled.span>
      {message && (
        <styled.div
          data-toast=""
          aria-hidden="true"
          position="fixed"
          right="4"
          bottom="4"
          zIndex="2001"
          px="4"
          py="3"
          bg="bg.surface"
          color="fg.default"
          borderWidth="1px"
          borderColor="border.default"
          borderRadius="md"
          boxShadow="dropdown"
          pointerEvents="none"
        >
          {message}
        </styled.div>
      )}
    </>
  );
}
