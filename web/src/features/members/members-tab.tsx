import { Notice } from "../../components/notice";
import { m } from "../../paraglide/messages";
import { useState } from "react";
import { toDisplayError } from "../../lib/app-error";
import { backend } from "../../lib/backend";
import { noMembership } from "./membership";
import { useMembership } from "./use-membership";
import { DevicePanel } from "./device-panel";
import { RemovalRecovery } from "./removal-recovery";
import { MembersPanel } from "./members-panel";

export function MembersTab({
  repoPath,
  recoveryTargets,
  rememberRecovery,
  clearRecovery,
}: {
  repoPath: string;
  recoveryTargets: string;
  rememberRecovery: (targets: string) => void;
  clearRecovery: (target: string) => void;
}) {
  const membership = useMembership(repoPath);
  const { members, requests } = membership.data ?? noMembership;
  const { loading, error, setError, reload: refresh } = membership;
  const [recoveryApplied, setRecoveryApplied] = useState(false);
  return (
    <>
      {recoveryTargets ? (
        <RemovalRecovery
          targets={recoveryTargets}
          onApplied={(target) => {
            clearRecovery(target);
            setRecoveryApplied(true);
          }}
        />
      ) : recoveryApplied ? (
        <Notice onDismiss={() => setRecoveryApplied(false)}>{m.members_recoveryComplete()}</Notice>
      ) : null}
      <MembersPanel
        members={members}
        requests={requests}
        loading={loading}
        error={error}
        hasRecoveryTargets={Boolean(recoveryTargets)}
        onRefresh={refresh}
        onApprove={async (deviceID, name) => {
          await backend.ApproveMember(deviceID, name);
          await refresh();
        }}
        onRemove={async (deviceID) => {
          try {
            await backend.RemoveMember(deviceID);
          } catch (err) {
            const error = toDisplayError(err);
            if (error.code === "removal_write_race" && error.params.targets) {
              rememberRecovery(error.params.targets);
            }
            throw err;
          } finally {
            await refresh();
          }
        }}
        onRolesChanged={refresh}
        onErrorDismiss={() => setError(null)}
      />
      <DevicePanel repoPath={repoPath} />
    </>
  );
}
