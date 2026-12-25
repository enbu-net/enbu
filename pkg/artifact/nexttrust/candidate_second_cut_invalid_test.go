package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateIncorrectSecondHistoryForTest constructs a synthetic
// correctly signed Cut with intentionally wrong display-history metadata.
// It is compiled only in tests and never returns scope keys.
func CandidateIncorrectSecondHistoryForTest(ctx context.Context, source *CandidateFixtureReader, in *CandidateSecondCutInput, valid *CandidateSecondCutPlan, signer signing.Signer, b CandidateFixtureBudget) (*CandidateSecondCutPlan, error) {
	return secretmem.Run(func() (*CandidateSecondCutPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		base, err := candidateOpenSecondBase(ctx, reader, in, b)
		if err != nil {
			return nil, err
		}
		defer base.context.scope.close()
		s := base.context.scope
		proof, err := candidateReadSuccessor(ctx, reader, s, &valid.Cut.Anchor, b)
		if err != nil {
			return nil, err
		}
		cut := *proof.body
		r := base.record
		prev := base.context.firstHistory
		limit := min(b.Payload.MaxBytes, 64<<10)
		// The one actual accepted edit is intentionally reported as two.
		plain, err := artifact.EncodeBounded(&candidateFirstHistoryPage{Under: r.anchor.ref, Term: r.anchor.grant.body.Term, Seq: cut.Seq, Previous: &prev, Groups: []candidateFirstHistoryGroup{{Commit: r.ref.Statement, Author: r.author, EditCount: 2, Edits: []candidateFirstHistoryEdit{{Artifact: r.changes.Edits[0].Artifact, Operation: candidateHistorySet}}}}}, limit)
		if err != nil {
			return nil, err
		}
		defer clear(plain)
		page, pageID, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryPage, s.key, plain, limit, b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		idxPlain, err := artifact.EncodeBounded(&candidateFirstHistoryIndex{Pages: []nextwire.ObjectID{prev, pageID}}, b.Payload.MaxBytes)
		if err != nil {
			return nil, err
		}
		defer clear(idxPlain)
		index, id, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.HistoryIndex, s.key, idxPlain, b.Payload.MaxBytes, b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		cut.History = id
		return candidateResignHistoryForTest(&cut, s.trust.card, signer, valid, index, page, b)
	})
}
func candidateResignHistoryForTest(cut *nextwire.Anchor, card *nextwire.DeviceCard, signer signing.Signer, valid *CandidateSecondCutPlan, index, page []byte, b CandidateFixtureBudget) (*CandidateSecondCutPlan, error) {
	body, _, err := nextwire.EncodeAnchorBody(cut, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	sig, err := nextwire.SignStatement(nextwire.AnchorStatement, body, card, signer, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	wire, ref, err := nextwire.EncodeTrustEnvelope(nextwire.AnchorStatement, body, []nextwire.Signature{sig}, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	snapshot := append([][]byte(nil), valid.Bundles[1].Objects...)
	snapshot[1] = index
	snapshot[3] = page
	bundles := []CandidateFixtureBundle{
		{Role: CandidateFixtureAnchorControl, Owner: ref, Objects: [][]byte{wire}},
		{Role: CandidateFixtureSnapshotRoot, Owner: ref, Objects: snapshot},
		{Role: CandidateFixtureCoverageRoot, Owner: ref, Objects: valid.Bundles[2].Objects},
	}
	_, locs, err := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: 128, MaxBytes: 32 << 20})
	if err != nil {
		return nil, err
	}
	return &CandidateSecondCutPlan{Cut: CandidateFixtureCut{Anchor: locs[0], Snapshot: locs[1], Coverage: locs[2]}, Bundles: bundles}, nil
}
