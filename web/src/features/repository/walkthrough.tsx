import { useId, type ReactNode } from "react";
import { SiGithub } from "@icons-pack/react-simple-icons";
import { Circle, CircleCheck, FolderOpen } from "lucide-react";
import { VStack, styled } from "styled-system/jsx";
import { Button, Heading, Text } from "../../components/ui";
import { m } from "../../paraglide/messages";

export function WelcomeSection({ title, children }: { title: string; children: ReactNode }) {
  const id = useId();
  return (
    <styled.section aria-labelledby={id}>
      <Heading as="h2" id={id} size="md" fontWeight="semibold" mb="3">
        {title}
      </Heading>
      {children}
    </styled.section>
  );
}

type Step = {
  title: string;
  body: string;
  done: boolean;
  action?: ReactNode;
};

/**
 * The way from sign-in to reading the team's secrets. Each step opens to tell
 * what it is for; the first one not done yet starts open.
 */
export function Walkthrough({
  signedIn,
  username,
  signingIn,
  opening,
  onSignIn,
  onBrowse,
}: {
  signedIn: boolean;
  username: string;
  signingIn: boolean;
  opening: boolean;
  onSignIn: () => void;
  onBrowse: () => void;
}) {
  const steps: Step[] = [
    {
      title: m.welcome_stepSignIn(),
      body:
        signedIn && username ? m.welcome_stepSignInDone({ username }) : m.welcome_stepSignInBody(),
      done: signedIn,
      action: signedIn ? undefined : (
        <Button
          size="sm"
          variant="outline"
          borderColor="border.strong"
          loading={signingIn}
          onClick={onSignIn}
        >
          <SiGithub size={14} aria-hidden="true" />
          {m.auth_connect()}
        </Button>
      ),
    },
    {
      title: m.welcome_stepOpen(),
      body: m.welcome_stepOpenBody(),
      done: false,
      action: (
        <Button
          size="sm"
          bg="accent.default"
          color="accent.fg"
          disabled={opening}
          onClick={onBrowse}
        >
          <FolderOpen size={14} aria-hidden="true" />
          {m.welcome_openFolder()}
        </Button>
      ),
    },
    { title: m.welcome_stepWorkspace(), body: m.welcome_stepWorkspaceBody(), done: false },
    { title: m.welcome_stepApprove(), body: m.welcome_stepApproveBody(), done: false },
  ];
  const firstOpen = steps.findIndex((step) => !step.done);
  const name = useId();

  return (
    <WelcomeSection title={m.welcome_walkthrough()}>
      <styled.ol
        display="flex"
        flexDirection="column"
        borderWidth="1px"
        borderColor="border.default"
        borderRadius="lg"
        bg="bg.surface"
        overflow="hidden"
      >
        {steps.map((step, index) => (
          <styled.li
            key={step.title}
            borderTopWidth={index ? "1px" : "0"}
            borderColor="border.default"
          >
            {/* details with a shared name open one at a time where supported, and independently elsewhere. */}
            <styled.details
              name={name}
              open={index === firstOpen}
              css={{ "&[open] > summary": { fontWeight: "semibold" } }}
            >
              <styled.summary
                display="flex"
                alignItems="center"
                gap="3"
                px="4"
                py="3"
                cursor="pointer"
                listStyle="none"
                _hover={{ bg: "bg.muted" }}
                css={{ "&::-webkit-details-marker": { display: "none" } }}
              >
                {step.done ? (
                  <CircleCheck size={18} color="var(--colors-status-success)" aria-hidden="true" />
                ) : (
                  <Circle size={18} color="var(--colors-fg-muted)" aria-hidden="true" />
                )}
                <span>
                  {step.title}
                  {step.done && <styled.span srOnly>{` (${m.welcome_done()})`}</styled.span>}
                </span>
              </styled.summary>
              <VStack alignItems="start" gap="3" px="4" pb="4" ps="11">
                <Text fontSize="sm" color="fg.subtle">
                  {step.body}
                </Text>
                {step.action}
              </VStack>
            </styled.details>
          </styled.li>
        ))}
      </styled.ol>
    </WelcomeSection>
  );
}
