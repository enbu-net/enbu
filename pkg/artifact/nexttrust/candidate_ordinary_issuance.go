package nexttrust

import (
	"bytes"
	"context"
	"crypto/sha512"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Local-only pending selection, not protocol SHA-256 and not a MAC.
type candidateOrdinarySelection [sha512.Size384]byte
type candidateOrdinaryIssuanceBody struct {
	_         struct{} `cbor:",toarray"`
	Body      candidateIssuanceBody
	Selection candidateOrdinarySelection
}
type candidateOrdinarySelectionBody struct {
	_       struct{} `cbor:",toarray"`
	Domain  string
	Prior   CandidatePinValue
	Commits []CandidateFixtureLocator
}

const candidateOrdinarySelectionLimit = 1 << 20

func candidateOrdinarySelectionDigest(commits []CandidateFixtureLocator, prior *CandidatePinValue, b ReplayBudget) (candidateOrdinarySelection, error) {
	if !prior.valid() {
		return candidateOrdinarySelection{}, artifact.ErrInvalid
	}
	if err := candidateScaleOrdinaryCommitBudget(commits, b); err != nil {
		return candidateOrdinarySelection{}, err
	}
	// Explicit local resource cap before clone or encoding, separate from
	// the protocol and from current fixture replay/readback limits.
	if len(commits) > 4096 {
		return candidateOrdinarySelection{}, nextwire.ErrPayloadBudget
	}
	ordered := slices.Clone(commits)
	slices.SortFunc(ordered, func(a, b CandidateFixtureLocator) int {
		return bytes.Compare(a.Owner.Statement[:], b.Owner.Statement[:])
	})
	for i := range ordered {
		loc := &ordered[i]
		if loc.Owner.Statement == (nextwire.StatementID{}) || loc.Owner.Object == (nextwire.ObjectID{}) || !candidateScaleReceiptLocator(loc, loc.Owner, CandidateFixtureCommitRoot) {
			return candidateOrdinarySelection{}, ErrReference
		}
		if i > 0 && ordered[i-1].Owner.Statement == loc.Owner.Statement {
			return candidateOrdinarySelection{}, ErrCandidateIssuanceConflict
		}
	}
	raw, err := artifact.EncodeBounded(&candidateOrdinarySelectionBody{Domain: "enbu.next.scale-ordinary.selection.v1", Prior: *prior, Commits: ordered}, candidateOrdinarySelectionLimit)
	if err != nil {
		return candidateOrdinarySelection{}, err
	}
	defer clear(raw)
	return sha512.Sum384(raw), nil
}
func candidateCheckOrdinaryPendingSelection(commits []CandidateFixtureLocator, prior *CandidatePinValue, pending *CandidateIssuance, b ReplayBudget) error {
	if pending == nil || pending.body.Kind != candidateScaleOrdinaryIssuanceKind || pending.body.Version != 5 || pending.selection != (candidateDeviceSelection{}) || pending.ordinarySelection == (candidateOrdinarySelection{}) || !prior.valid() || pending.body.Prior != *prior {
		return ErrCandidateIssuanceConflict
	}
	sel, err := candidateOrdinarySelectionDigest(commits, prior, b)
	if err != nil {
		return err
	}
	if sel != pending.ordinarySelection {
		return ErrCandidateIssuanceConflict
	}
	return nil
}

func PrepareCandidateScaleOrdinaryIssuance(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, commits []CandidateFixtureLocator, plan *CandidateCutPlan, retained map[nextwire.ObjectID]CandidateFixtureLocator, b CandidateFixtureBudget, limit int) (*VerifiedCandidateIssuance, error) {
	if base == nil || initial == nil || plan == nil || !prior.valid() {
		return nil, artifact.ErrInvalid
	}
	if len(retained) > 8192 {
		return nil, nextwire.ErrPayloadBudget
	}
	sel, err := candidateOrdinarySelectionDigest(commits, &prior.proof.value, b.Replay)
	if err != nil {
		return nil, err
	}
	pending, err := encodeCandidateIssuanceWithSelections(plan, &prior.proof.value, limit, candidateScaleOrdinaryIssuanceKind, 5, candidateDeviceSelection{}, sel)
	if err != nil {
		return nil, err
	}
	return VerifyRecoveredCandidateScaleOrdinaryIssuance(ctx, base, initial, prior, commits, pending, retained, b)
}
func VerifyRecoveredCandidateScaleOrdinaryIssuance(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, commits []CandidateFixtureLocator, pending *CandidateIssuance, retained map[nextwire.ObjectID]CandidateFixtureLocator, b CandidateFixtureBudget) (*VerifiedCandidateIssuance, error) {
	if base == nil || initial == nil || !prior.valid() || pending == nil || pending.reader == nil {
		return nil, artifact.ErrInvalid
	}
	if len(retained) > 8192 {
		return nil, nextwire.ErrPayloadBudget
	}
	if err := candidateCheckOrdinaryPendingSelection(commits, &prior.proof.value, pending, b.Replay); err != nil {
		return nil, err
	}
	commits = slices.Clone(commits)
	return candidateVerifyPendingScale(ctx, base, initial, prior, pending, retained, b, func(reader candidateObjectReader, old *candidateMembershipContext) (*candidateMembershipContext, error) {
		return candidateCheckScaleOrdinaryCut(ctx, reader, old, initial, commits, &pending.cut, b)
	})
}
func CheckPreparedScaleOrdinarySelection(p *VerifiedCandidateIssuance, commits []CandidateFixtureLocator, prior *CandidateScaleAuthorityReceipt, b ReplayBudget) error {
	if p == nil || p.issuance == nil || !prior.valid() {
		return artifact.ErrInvalid
	}
	return candidateCheckOrdinaryPendingSelection(commits, &prior.proof.value, p.issuance, b)
}

// IsScaleOrdinary classifies local candidate pending/receipt mode only;
// it adds no authorization or publication proof to decoded bytes.
func (p *CandidateIssuance) IsScaleOrdinary() bool {
	return p != nil && p.reader != nil && p.body.Kind == candidateScaleOrdinaryIssuanceKind && p.body.Version == 5 && p.ordinarySelection != (candidateOrdinarySelection{})
}
func (r *CandidatePinReceipt) IsScaleOrdinary() bool {
	return r != nil && r.ordinarySelection != (candidateOrdinarySelection{}) && r.valid()
}
