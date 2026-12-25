package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type CandidateAfterRemovalInput struct {
	Request CandidateReaderRemovalInput
	Removal CandidateFixtureCut
}
type CandidateRemovalRekeyInput struct {
	Context   CandidateAfterRemovalInput
	NewCommit CandidateFixtureLocator
}
type candidatePostRemovalBase struct {
	previous *candidateRemovalAuthorBase
	checked  *candidateImmediateRemovalProof
}

func (p *candidatePostRemovalBase) close() { p.checked.scope.close(); p.previous.scope.close() }
func candidateOpenPostRemoval(ctx context.Context, reader candidateObjectReader, in *CandidateAfterRemovalInput, b CandidateFixtureBudget) (*candidatePostRemovalBase, error) {
	if in == nil {
		return nil, artifact.ErrInvalid
	}
	prior, err := candidateOpenRemovalAuthor(ctx, reader, &in.Request, b)
	if err != nil {
		return nil, err
	}
	checked, err := candidateCheckImmediateRemoval(ctx, reader, prior, &in.Request, &in.Removal, b)
	if err != nil {
		prior.scope.close()
		return nil, err
	}
	return &candidatePostRemovalBase{previous: prior, checked: checked}, nil
}
func candidatePostRemovalSigner(p *candidatePostRemovalBase, signer signing.Signer) error {
	s := p.checked.scope
	role := s.roles[s.trust.device]
	if role == nil || s.trust.device != s.trust.grant.body.Authority || !slices.Contains(role.person.Rights, nextwire.WriteRight) || !signer.Public().Equal(role.card.Key) {
		return artifact.ErrAuthority
	}
	return nil
}

// PrepareCandidatePostRemovalCreation signs a narrow one-new-inline edit
// under the independently verified actual removal Anchor. No prior device
// key is needed, no old material is erased, and no publication happens here.
func PrepareCandidatePostRemovalCreation(ctx context.Context, source *CandidateFixtureReader, in *CandidateAfterRemovalInput, signer signing.Signer, req *CandidateCreationInput, b CandidateCreationBudget) (*CandidateCreationPlan, error) {
	if source == nil || in == nil || signer == nil || req == nil || req.Blob {
		return nil, artifact.ErrInvalid
	}
	if b.MaxMaterialBytes < 0 || len(req.Data) > b.MaxMaterialBytes || b.MaxChunks < 0 || b.MaxChunks > 4096 || b.MaxPlanBytes <= 0 || len(req.Data) > b.MaxPlanBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateCreationPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		base, err := candidateOpenPostRemoval(ctx, reader, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer base.close()
		if err := candidatePostRemovalSigner(base, signer); err != nil {
			return nil, err
		}
		s := base.checked.scope
		return candidateAuthorCreation(ctx, s, s.trust.card, signer, req, b)
	})
}
func candidatePostRemovalReplay(ctx context.Context, reader candidateObjectReader, p *candidatePostRemovalBase, in *CandidateRemovalRekeyInput, b CandidateFixtureBudget) (*replayCoreResult, *replayRecord, nextwire.VersionID, error) {
	s := p.checked.scope
	commit, err := candidateCommit(ctx, reader, s, &in.NewCommit, b)
	if err != nil {
		return nil, nil, nextwire.VersionID{}, err
	}
	ch := commit.record.changes
	if len(ch.Edits) != 1 || ch.Edits[0].Create == nil || ch.Edits[0].Value == nil || ch.Edits[0].Value.Material.Blob != nil || len(p.checked.snapshot.candidates) != 1 {
		return nil, nil, nextwire.VersionID{}, ErrHandoverUnsupported
	}
	old := p.checked.snapshot.candidates[0]
	if old.Value == nil || old.Value.Material.Blob == nil || old.Previous != nil {
		return nil, nil, nextwire.VersionID{}, ErrHandoverUnsupported
	}
	core, err := replayEpochCore(s.trust.anchor, p.checked.snapshot.candidates, []*replayRecord{&commit.record}, b.Replay)
	if err != nil {
		return nil, nil, nextwire.VersionID{}, err
	}
	if len(core.live) != 2 || len(core.applied) != 1 {
		return nil, nil, nextwire.VersionID{}, ErrCandidateMembershipTransition
	}
	return core, &commit.record, old.Version, nil
}
