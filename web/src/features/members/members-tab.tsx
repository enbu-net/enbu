import { Notice } from "../../components/notice";
import { m } from "../../paraglide/messages";
import { useState } from "react";
import { noMembership } from "./membership";
import { useMemberActions, useMembership } from "./use-membership";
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
  const actions = useMemberActions(refresh, rememberRecovery);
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
        onApprove={actions.approve}
        onReject={actions.reject}
        onDeleteOldRequests={actions.deleteOldRequests}
        onRemove={actions.remove}
        onRolesChanged={refresh}
        onErrorDismiss={() => setError(null)}
      />
      <DevicePanel repoPath={repoPath} />
    </>
  );
}
