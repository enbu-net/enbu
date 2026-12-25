package nexttrust

import (
	"context"
	"slices"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

type CandidateAuthoredAdmissionInput struct {
	Request             CandidateReaderAdmissionInput
	Cut                 CandidateFixtureCut
	ParticipantIdentity *agefile.HybridIdentity
}
type CandidateAuthoredAdmissionObservation struct {
	Admission                                                                   *CandidateFixtureAdmissionObservation
	Join                                                                        nextwire.RecordRef
	ReaderOnly, OldAudienceHistory, NewAudienceHistoryDenied, FirstFenceChanged bool
}

// CheckCandidateAuthoredAdmission independently checks actual explicit
// signed join approval, both continuing/new reader paths, exact old
// material projection, and the old history audience. No root change,
// writer-only promotion, removal, durable membership or pin acceptance.
func CheckCandidateAuthoredAdmission(ctx context.Context, source candidateFixtureSource, in *CandidateAuthoredAdmissionInput, b CandidateFixtureBudget) (*CandidateAuthoredAdmissionObservation, error) {
	if source == nil || in == nil || in.ParticipantIdentity == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateAuthoredAdmissionObservation, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		ready, err := candidateOpenAdmissionAuthor(ctx, reader, &in.Request, b)
		if err != nil {
			return nil, err
		}
		defer ready.base.scope.close()
		return candidateCheckAuthoredAdmission(ctx, reader, ready, in, b)
	})
}
func candidateCheckAuthoredAdmission(ctx context.Context, reader candidateObjectReader, ready *candidateAdmissionAuthorBase, in *CandidateAuthoredAdmissionInput, b CandidateFixtureBudget) (*CandidateAuthoredAdmissionObservation, error) {
	base := ready.base
	req := &CandidateFixtureAdmissionInput{Initial: in.Request.First.Initial, Commits: []CandidateFixtureLocator{in.Request.First.Commit}, Cut: in.Cut, Mode: CandidateFixtureAddReader, Participant: ready.join.Device, ParticipantIdentity: in.ParticipantIdentity, MaterialReads: []CandidateFixtureMaterialRequest{{Version: base.core.live[0].Version, Mode: CandidateMaterialFull, Source: CandidateMaterialSuccessorRoot}}}
	got, err := candidateAdmissionStep(ctx, reader, base.scope, base.snapshot, base.core, req, nil, b)
	if err != nil {
		return nil, err
	}
	defer got.scope.close()
	role, err := got.scope.roleFor(ctx, reader, ready.join.Device, nil, b)
	if err != nil {
		return nil, err
	}
	if role.person.Name != in.Request.Approval.Name || !slices.Equal(role.person.Rights, []nextwire.RosterRight{nextwire.ReadRight}) ||
		!role.card.Key.Equal(ready.join.Request.Card.Key) || role.card.Recipient != ready.join.Request.Card.Recipient {
		return nil, ErrCandidateMembershipTransition
	}
	if err := candidateCheckAdmissionOldHistory(ctx, reader, base, got.scope, &in.Cut.Snapshot, b); err != nil {
		return nil, err
	}
	return &CandidateAuthoredAdmissionObservation{Admission: got.observation, Join: ready.join.Ref, ReaderOnly: true, OldAudienceHistory: true, NewAudienceHistoryDenied: true, FirstFenceChanged: base.scope.roster[0].First != got.scope.roster[0].First}, nil
}
func candidateCheckAdmissionOldHistory(ctx context.Context, reader candidateObjectReader, base *candidateFirstCutBase, newScope *candidateAuthenticatedScope, loc *CandidateFixtureLocator, b CandidateFixtureBudget) error {
	cut := newScope.trust.anchor
	raw, err := candidateSecondHistoryPlain(ctx, reader, newScope, cut, loc, cut.body.History, nextwire.HistoryIndex, b.Payload.MaxBytes, b)
	if err != nil {
		return err
	}
	defer clear(raw)
	var index candidateFirstHistoryIndex
	if err := artifact.DecodeBounded(raw, &index, b.Payload.MaxBytes); err != nil {
		return err
	}
	if len(index.Pages) != 1 {
		return ErrCandidateHistoryMismatch
	}
	pack, err := candidateFetchPack(ctx, reader, loc, cut, index.Pages[0], nextwire.HistoryPage, b.MaxPackBytes)
	if err != nil {
		return err
	}
	limit := min(b.Payload.MaxBytes, 64<<10)
	plain, err := candidateOpenPack(pack, base.scope.key, limit)
	if err != nil {
		return err
	}
	defer clear(plain)
	var page candidateFirstHistoryPage
	if err := artifact.DecodeBounded(plain, &page, limit); err != nil {
		return err
	}
	if _, err := candidateVerifiedBoundedHistory(&page, nil, base.record, cut); err != nil {
		return err
	}
	return candidateRejectOtherKey(pack, newScope, b)
}
