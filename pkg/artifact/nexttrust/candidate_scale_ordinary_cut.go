package nexttrust

import (
	"bytes"
	"context"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// PrepareCandidateScaleOrdinaryCut prepares a nonempty unchanged-key,
// unchanged-membership direct opaque-file cut against an actually
// reopened scale authority receipt, not a Join or recovery operation.
// Retention horizon is preserved, no deletion plan or source import.
// No durable pin, publication or default app activation.
func PrepareCandidateScaleOrdinaryCut(ctx context.Context, source *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, commits []CandidateFixtureLocator, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	if source == nil || initial == nil || !prior.valid() || signer == nil {
		return nil, artifact.ErrInvalid
	}
	if err := candidateScaleOrdinaryCommitBudget(commits, b.Fixture.Replay); err != nil {
		return nil, err
	}
	commits = slices.Clone(commits)
	return secretmem.Run(func() (*CandidateCutPlan, error) {
		r, err := source.openScaleOperation(prior.proof, nil)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, r, initial, prior.proof, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		return candidateAuthorScaleOrdinaryCut(ctx, r, old, commits, signer, b)
	})
}

func candidateScaleOrdinaryCommitBudget(commits []CandidateFixtureLocator, b ReplayBudget) error {
	if len(commits) > b.MaxCommits {
		return nextwire.ErrPayloadBudget
	}
	if len(commits) == 0 {
		return ErrHandoverUnsupported
	}
	return nil
}

func candidateAuthorScaleOrdinaryCut(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, commits []CandidateFixtureLocator, signer signing.Signer, b CandidateFirstCutBudget) (*CandidateCutPlan, error) {
	if err := candidateOrdinaryOpaqueState(old); err != nil {
		return nil, err
	}
	s := old.scope
	prev := s.trust.anchor
	if !signer.Public().Equal(s.trust.card.Key) {
		return nil, artifact.ErrAuthority
	}
	records, err := candidateCommitRecords(ctx, reader, s, commits, b.Fixture)
	if err != nil {
		return nil, err
	}
	if err = candidateOrdinaryOpaqueRecords(records); err != nil {
		return nil, err
	}
	horizon, err := candidateOrdinaryPreservedHorizon(prev)
	if err != nil {
		return nil, err
	}
	keys := prev.body.Keys
	keys.Skips = candidateExpectedSkips(old.anchors, prev.body.Seq+1)
	cut := &nextwire.Anchor{Workspace: prev.body.Workspace, Scope: prev.body.Scope, Grant: prev.grant.ref, Seq: prev.body.Seq + 1, Previous: &prev.ref, Horizon: &horizon, Keys: keys}
	data := &CandidateMembershipChange{Commits: commits}
	snap, cov, _, err := candidateAuthorMembershipRecords(ctx, reader, old, data, records, cut, s.key, b, true)
	if err != nil {
		return nil, err
	}
	// Unchanged controls remain in their exact prior permanent roots.
	// Only the signed new Anchor is introduced.
	return candidateSealGenericMembership(ctx, s, cut, nil, snap, cov, signer, b)
}

// The spec moves the horizon only past coverage no longer needed.
// An ordinary cut without a verified retention/deletion plan must
// not advance an existing horizon. Genesis has no predecessor.
func candidateOrdinaryPreservedHorizon(prev *AnchorProof) (nextwire.RecordRef, error) {
	if !prev.valid() {
		return nextwire.RecordRef{}, artifact.ErrInvalid
	}
	if prev.body.Horizon != nil {
		return *prev.body.Horizon, nil
	}
	if prev.body.Seq != 0 {
		return nextwire.RecordRef{}, ErrLink
	}
	return prev.ref, nil
}

// This local candidate deliberately does not silently compute Previous,
// merge text/dotenv, or expire old sole tombstones with no retention
// proof. Existing opaque conflicts are preserved; direct new tombstone
// can be introduced, never dropped by this cut.
func candidateOrdinaryOpaqueState(old *candidateMembershipContext) error {
	if old == nil || old.scope == nil || old.snapshot == nil {
		return artifact.ErrInvalid
	}
	s := old.scope
	if s.trust.device != s.trust.grant.body.Authority || s.membership == nil {
		return artifact.ErrAuthority
	}
	if old.rekey.pending() || s.trust.anchor.body.Seq >= CandidateBoundedHistoryLimit {
		return ErrHandoverUnsupported
	}
	counts := make(map[nextwire.ArtifactID]int, len(old.snapshot.candidates))
	for i := range old.snapshot.candidates {
		c := &old.snapshot.candidates[i]
		counts[c.Version.Artifact]++
		if c.Previous != nil || c.Value != nil && c.Value.Metadata.Merge != nextwire.MergeOpaque {
			return ErrHandoverUnsupported
		}
	}
	for i := range old.snapshot.candidates {
		c := &old.snapshot.candidates[i]
		if c.Value == nil && counts[c.Version.Artifact] == 1 {
			return ErrHandoverUnsupported
		}
	}
	return nil
}
func candidateOrdinaryOpaqueRecords(records []*replayRecord) error {
	for _, r := range records {
		if !r.valid() || r.changes.Origin != nil {
			return ErrHandoverUnsupported
		}
		for i := range r.changes.Edits {
			v := r.changes.Edits[i].Value
			if v != nil && v.Metadata.Merge != nextwire.MergeOpaque {
				return ErrHandoverUnsupported
			}
		}
	}
	return nil
}

// VerifyCandidatePublishedScaleOrdinaryCut independently reads an
// exact published unchanged-key successor using the actual prior
// authority receipt. It cannot substitute pending in-memory bytes
// or accept a Join; returns only an opaque proof, does not persist.
func VerifyCandidatePublishedScaleOrdinaryCut(ctx context.Context, source *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, commits []CandidateFixtureLocator, cut *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidatePinReceipt, *CandidateScaleAuthorityReceipt, error) {
	if source == nil || initial == nil || !prior.valid() || cut == nil {
		return nil, nil, artifact.ErrInvalid
	}
	if err := candidateScaleOrdinaryCommitBudget(commits, b.Replay); err != nil {
		return nil, nil, err
	}
	selection, err := candidateOrdinarySelectionDigest(commits, &prior.proof.value, b.Replay)
	if err != nil {
		return nil, nil, err
	}
	if err := candidateValidateScaleRoutes(source, prior.proof, &cut.Anchor); err != nil {
		return nil, nil, err
	}
	commits = slices.Clone(commits)
	result, err := secretmem.Run(func() (*candidateScalePublishedResult, error) {
		p := prior.proof
		verified := maps.Clone(p.verified)
		r, err := source.candidateSeriesOperation(verified)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, r, initial, p, b)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		delta, ok := r.(*candidateDeltaSession)
		if !ok {
			return nil, artifact.ErrInvalid
		}
		audit := &candidateScalePublishedAuditReader{base: delta, cut: *cut, seen: make(map[CandidateFixtureLocator]map[nextwire.ObjectID]bool)}
		next, err := candidateCheckScaleOrdinaryCut(ctx, audit, old, initial, commits, cut, b)
		if err != nil {
			return nil, err
		}
		defer next.scope.close()
		if err = audit.complete(); err != nil {
			return nil, err
		}
		if err = candidateOrdinarySingleControlRoot(audit); err != nil {
			return nil, err
		}
		verified[next.scope.trust.anchor.ref] = next.scope.trust.anchor
		proof, err := candidateMakeScaleAuthorityReceipt(next, verified, cut)
		if err != nil {
			return nil, err
		}
		pin := &CandidatePinReceipt{proof: candidatePinSuccessor, value: proof.value, prior: p.value, cut: *cut, scale: proof, ordinarySelection: selection}
		if !pin.valid() {
			return nil, artifact.ErrInvalid
		}
		return &candidateScalePublishedResult{pin: pin, authority: &CandidateScaleAuthorityReceipt{proof: proof}}, nil
	})
	if err != nil {
		return nil, nil, err
	}
	return result.pin, result.authority, nil
}

func candidateCheckScaleOrdinaryCut(ctx context.Context, reader candidateObjectReader, old *candidateMembershipContext, initial *CandidateFixtureInput, commits []CandidateFixtureLocator, loc *CandidateFixtureCut, b CandidateFixtureBudget) (*candidateMembershipContext, error) {
	if err := candidateOrdinaryOpaqueState(old); err != nil {
		return nil, err
	}
	s := old.scope
	prev := s.trust.anchor
	cut, err := candidateReadSuccessor(ctx, reader, s, &loc.Anchor, b)
	if err != nil {
		return nil, err
	}
	horizon, err := candidateOrdinaryPreservedHorizon(prev)
	if err != nil {
		return nil, err
	}
	if cut.body.Horizon == nil || *cut.body.Horizon != horizon || !slices.Equal(cut.body.Keys.Skips, candidateExpectedSkips(old.anchors, cut.body.Seq)) {
		return nil, ErrLink
	}
	records, err := candidateCommitRecords(ctx, reader, s, commits, b)
	if err != nil {
		return nil, err
	}
	if err = candidateOrdinaryOpaqueRecords(records); err != nil {
		return nil, err
	}
	trust := candidateTransitionTrust(s.trust, cut, &loc.Anchor, s.trust.device)
	next, err := candidateOpenTransitionScope(ctx, reader, trust, initial.Identity, b)
	if err != nil {
		return nil, err
	}
	keep := false
	defer func() {
		if !keep {
			next.close()
		}
	}()
	if !sameContinuingPerson(s, next) || !bytes.Equal(s.key, next.key) || s.rootFingerprint != next.rootFingerprint {
		return nil, ErrCandidateMembershipTransition
	}
	proof, history, err := candidateMembershipDataRecords(ctx, reader, old, next, records, loc, false, b, true)
	if err != nil {
		return nil, err
	}
	next.membership = candidateCloneRosterMembership(s.membership)
	keep = true
	return &candidateMembershipContext{scope: next, snapshot: proof.snapshot, snapshotRoot: loc.Snapshot, anchors: append(slices.Clone(old.anchors), cut.ref), scaleOwners: append(slices.Clone(old.scaleOwners), loc.Anchor), history: history, rekey: old.rekey.clone(), retiredScaleDevices: maps.Clone(old.retiredScaleDevices)}, nil
}

func candidateOrdinarySingleControlRoot(audit *candidateScalePublishedAuditReader) error {
	session, ok := audit.base.reader.(*candidateOCIReadSession)
	if !ok {
		return artifact.ErrInvalid
	}
	desc := session.manifests[audit.cut.Anchor]
	if len(desc) != 1 {
		return ErrCandidateIssuanceInventory
	}
	if _, ok := desc[audit.cut.Anchor.Owner.Object]; !ok {
		return ErrCandidateIssuanceInventory
	}
	return nil
}
