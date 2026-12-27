package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidatePromotedWriterUpdateForTest creates and independently checks
// one real direct update with the actual participant key, now authorized
// by the verified promoted roster. This test-only author does not
// publish or activate a new product data path.
func CandidatePromotedWriterUpdateForTest(ctx context.Context, source *CandidateFixtureOCIReader, in *CandidateAuthoredPromotionInput, signer signing.Signer, b CandidateCreationBudget) (*CandidateCreationPlan, error) {
	return secretmem.Run(func() (*CandidateCreationPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		base, err := candidateOpenPromotionBase(ctx, reader, &in.Request, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer base.scope.close()
		got, err := candidateCheckPromotionTransition(ctx, reader, base, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer got.scope.close()
		target := candidateTransitionTrust(got.scope.trust, got.scope.trust.anchor, &in.Cut.Anchor, base.device)
		part, err := candidateOpenTransitionScope(ctx, reader, target, in.ParticipantIdentity, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer part.close()
		role := part.roles[base.device]
		if role == nil || !slices.Contains(role.person.Rights, nextwire.WriteRight) || !signer.Public().Equal(role.card.Key) {
			return nil, artifact.ErrAuthority
		}
		v := got.snapshot.candidates[0].Version
		req := &CandidateCreationInput{Metadata: nextwire.Metadata{Name: "actual promoted writer", MediaType: "application/octet-stream", Merge: nextwire.MergeOpaque, Tags: []string{}, Annotations: map[string]string{}}, Data: []byte("approved writer update")}
		plan, err := candidateAuthorSingleEdit(ctx, part, role.card, signer, req, b, v.Artifact, nil, []nextwire.VersionID{v})
		if err != nil {
			return nil, err
		}
		return candidateVerifyPromotedWriterUpdate(ctx, reader, got, plan, b.Fixture)
	})
}
func candidateVerifyPromotedWriterUpdate(ctx context.Context, reader candidateObjectReader, checked *candidateAdmissionChecked, plan *CandidateCreationPlan, b CandidateFixtureBudget) (*CandidateCreationPlan, error) {
	pending, _, err := BuildCandidateFixtureReader([]CandidateFixtureBundle{plan.Bundle}, CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: 8, MaxBytes: 4 << 20})
	if err != nil {
		return nil, err
	}
	overlay := &issuanceAuditReader{base: reader, pending: pending, seen: make(map[CandidateFixtureLocator]map[nextwire.ObjectID]bool)}
	commit, err := candidateCommit(ctx, overlay, checked.scope, &plan.Locator, b)
	if err != nil {
		return nil, err
	}
	core, err := replayEpochCore(checked.scope.trust.anchor, checked.snapshot.candidates, []*replayRecord{&commit.record}, b.Replay)
	if err != nil {
		return nil, err
	}
	if len(core.applied) != 1 || core.applied[0] != plan.Commit.Statement || len(core.live) != 1 || core.live[0].Version != plan.Version {
		return nil, ErrCandidateCoverageMismatch
	}
	return plan, nil
}
