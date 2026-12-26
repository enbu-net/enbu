package nexttrust

import (
	"context"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type issuanceAuditReader struct {
	base    candidateObjectReader
	pending *CandidateFixtureReader
	seen    map[CandidateFixtureLocator]map[nextwire.ObjectID]bool
}

func (r *issuanceAuditReader) candidateOperation() (candidateObjectReader, error) { return r, nil }
func (r *issuanceAuditReader) Get(ctx context.Context, loc *CandidateFixtureLocator, id nextwire.ObjectID, budget int) ([]byte, error) {
	if _, ok := r.pending.roots[*loc]; !ok {
		return r.base.Get(ctx, loc, id, budget)
	}
	raw, err := r.pending.Get(ctx, loc, id, budget)
	if err == nil {
		if r.seen[*loc] == nil {
			r.seen[*loc] = make(map[nextwire.ObjectID]bool)
		}
		r.seen[*loc][id] = true
	}
	return raw, err
}

// VerifyRecoveredCandidateIssuance refuses unused objects, even if signed
// references otherwise verify. This prevents extra unchecked disk bytes
// being exposed as publication material. No network write is performed.
func VerifyRecoveredCandidateIssuance(ctx context.Context, base *CandidateFixtureReader, input *CandidateFirstCutInput, pending *CandidateIssuance, prior *CandidatePinReceipt, budget CandidateFixtureBudget) (*VerifiedCandidateIssuance, error) {
	if base == nil {
		return nil, artifact.ErrInvalid
	}
	return verifyRecoveredCandidateIssuance(ctx, base, input, pending, prior, budget)
}

// VerifyRecoveredCandidateIssuanceOCI reads the exact prior objects from
// actual OCI fixture storage before any new publication. A caller cannot
// replace that boundary with a trusted routing or plaintext assertion.
func VerifyRecoveredCandidateIssuanceOCI(ctx context.Context, base *CandidateFixtureOCIReader, input *CandidateFirstCutInput, pending *CandidateIssuance, prior *CandidatePinReceipt, budget CandidateFixtureBudget) (*VerifiedCandidateIssuance, error) {
	if base == nil {
		return nil, artifact.ErrInvalid
	}
	return verifyRecoveredCandidateIssuance(ctx, base, input, pending, prior, budget)
}
func verifyRecoveredCandidateIssuance(ctx context.Context, base candidateFixtureSource, input *CandidateFirstCutInput, pending *CandidateIssuance, prior *CandidatePinReceipt, budget CandidateFixtureBudget) (*VerifiedCandidateIssuance, error) {
	if base == nil || input == nil || pending == nil || pending.reader == nil || !prior.valid() || prior.value.Sequence != 0 || pending.body.Kind != candidateIssuanceKind || pending.body.Version != 1 || pending.body.Prior != prior.value {
		return nil, artifact.ErrInvalid
	}
	p, err := candidateIssuanceGenesisValue(ctx, base, input, budget)
	if err != nil {
		return nil, err
	}
	if p != prior.value {
		return nil, ErrCandidatePinIdentity
	}
	return verifyCandidatePendingInventory(ctx, base, pending, func(r candidateFixtureSource) (nextwire.RecordRef, error) {
		got, err := CheckCandidateFirstCut(ctx, r, input, &pending.cut, budget)
		if err != nil {
			return nextwire.RecordRef{}, err
		}
		return got.Anchor, nil
	})
}

func VerifyRecoveredCandidateSecondIssuance(ctx context.Context, base *CandidateFixtureReader, input *CandidateSecondCutInput, pending *CandidateIssuance, prior *CandidatePinReceipt, budget CandidateFixtureBudget) (*VerifiedCandidateIssuance, error) {
	if base == nil {
		return nil, artifact.ErrInvalid
	}
	return verifyRecoveredCandidateSecondIssuance(ctx, base, input, pending, prior, budget)
}
func VerifyRecoveredCandidateSecondIssuanceOCI(ctx context.Context, base *CandidateFixtureOCIReader, input *CandidateSecondCutInput, pending *CandidateIssuance, prior *CandidatePinReceipt, budget CandidateFixtureBudget) (*VerifiedCandidateIssuance, error) {
	if base == nil {
		return nil, artifact.ErrInvalid
	}
	return verifyRecoveredCandidateSecondIssuance(ctx, base, input, pending, prior, budget)
}
func verifyRecoveredCandidateSecondIssuance(ctx context.Context, base candidateFixtureSource, input *CandidateSecondCutInput, pending *CandidateIssuance, prior *CandidatePinReceipt, budget CandidateFixtureBudget) (*VerifiedCandidateIssuance, error) {
	if base == nil || input == nil || pending == nil || pending.reader == nil || !prior.valid() || prior.value.Sequence != 1 ||
		pending.body.Kind != candidateIssuanceKind || pending.body.Version != 1 || pending.body.Prior != prior.value || prior.cut != input.Context.Previous {
		return nil, artifact.ErrInvalid
	}
	p, err := candidateIssuanceGenesisValue(ctx, base, &input.Context.First, budget)
	if err != nil {
		return nil, err
	}
	first, err := CheckCandidateFirstCut(ctx, base, &input.Context.First, &input.Context.Previous, budget)
	if err != nil {
		return nil, err
	}
	p.Anchor = first.Anchor
	p.Sequence = 1
	if p != prior.value {
		return nil, ErrCandidatePinIdentity
	}
	return verifyCandidatePendingInventory(ctx, base, pending, func(r candidateFixtureSource) (nextwire.RecordRef, error) {
		got, err := CheckCandidateSecondCut(ctx, r, input, &pending.cut, budget)
		if err != nil {
			return nextwire.RecordRef{}, err
		}
		return got.Anchor, nil
	})
}
func candidateIssuanceGenesisValue(ctx context.Context, base candidateFixtureSource, input *CandidateFirstCutInput, budget CandidateFixtureBudget) (CandidatePinValue, error) {
	obs, err := CheckCandidateGenesis(ctx, base, &input.Initial, &input.InitialCoverage, budget)
	if err != nil {
		return CandidatePinValue{}, err
	}
	return CandidatePinValue{Workspace: obs.Workspace, Scope: obs.Scope, Device: obs.Device, Root: obs.Genesis, Grant: input.Initial.Grant.Owner, Anchor: obs.Anchor, Term: 1, Sequence: 0}, nil
}
func verifyCandidatePendingInventory(ctx context.Context, base candidateFixtureSource, pending *CandidateIssuance, check func(candidateFixtureSource) (nextwire.RecordRef, error)) (*VerifiedCandidateIssuance, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	source, err := base.candidateOperation()
	if err != nil {
		return nil, err
	}
	r := &issuanceAuditReader{base: source, pending: pending.reader, seen: make(map[CandidateFixtureLocator]map[nextwire.ObjectID]bool)}
	anchor, err := check(r)
	if err != nil {
		return nil, err
	}
	if anchor != pending.body.Next.Anchor {
		return nil, ErrReference
	}
	for loc, root := range pending.reader.roots {
		if len(root.objects) != len(r.seen[loc]) {
			return nil, ErrCandidateIssuanceInventory
		}
	}
	return &VerifiedCandidateIssuance{issuance: pending}, nil
}

// MatchesCandidateIssuance is only usable with independently accepted exact
// OCI readback. The signed Anchor and its full root locators must agree;
// matching statement ID alone cannot clean an outbox.
func MatchesCandidateIssuance(p *CandidateIssuance, r *CandidatePinReceipt) bool {
	if p == nil || !r.valid() || r.proof != candidatePinSuccessor || r.prior != p.body.Prior || r.value != p.body.Next || r.cut != p.cut {
		return false
	}
	if p.body.Kind == candidateScaleOrdinaryIssuanceKind && p.body.Version == 5 {
		return r.scale != nil && r.selection == (candidateDeviceSelection{}) && p.selection == (candidateDeviceSelection{}) && p.ordinarySelection != (candidateOrdinarySelection{}) && p.ordinarySelection == r.ordinarySelection
	}
	if p.ordinarySelection != (candidateOrdinarySelection{}) || r.ordinarySelection != (candidateOrdinarySelection{}) {
		return false
	}
	return (p.body.Kind == candidateMembershipIssuanceKind && p.body.Version == 2 && r.membership != nil) ||
		(p.body.Kind == candidateIssuanceKind && p.body.Version == 1 && r.membership == nil && r.scale == nil) ||
		(p.body.Kind == candidateScaleIssuanceKind && p.body.Version == 3 && r.scale != nil && r.selection == (candidateDeviceSelection{})) ||
		(p.body.Kind == candidateScaleDeviceIssuanceKind && p.body.Version == 4 && r.scale != nil && p.selection == r.selection && p.selection != (candidateDeviceSelection{}))
}
