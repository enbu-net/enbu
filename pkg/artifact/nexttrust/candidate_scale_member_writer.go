package nexttrust

import (
	"context"
	"maps"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateScaleMemberWriterWitness is only the public immutable
// known accepted same-term scope and exact owner locators. It cannot
// issue or persist an authority receipt, assert rights, or yield raw
// membership inventory, history, rekey commitments or private keys.
type CandidateScaleMemberWriterWitness struct {
	position         CandidatePinValue
	mode             CandidateFixturePathMode
	anchor, snapshot CandidateFixtureLocator
	verified         map[nextwire.RecordRef]*AnchorProof
	owners           map[nextwire.RecordRef]CandidateFixtureLocator
}

// NewCandidateScaleMemberWriterWitness projects only public evidence
// from an actual independently checked in-process authority state.
// Refuse incomplete rekey at projection. This is not a cold/newest
// proof or an authorization decision about any member.
func NewCandidateScaleMemberWriterWitness(prior *CandidateScaleAuthorityReceipt) (*CandidateScaleMemberWriterWitness, error) {
	if !prior.valid() {
		return nil, artifact.ErrInvalid
	}
	p := prior.proof
	if p.rekey.pending() {
		return nil, ErrHandoverUnsupported
	}
	w := &CandidateScaleMemberWriterWitness{position: p.value, mode: p.pathMode, anchor: p.cut.Anchor, snapshot: p.cut.Snapshot, verified: maps.Clone(p.verified), owners: candidateScaleOwnerMap(p)}
	if !w.valid() {
		return nil, artifact.ErrInvalid
	}
	return w, nil
}
func (w *CandidateScaleMemberWriterWitness) valid() bool {
	if w == nil || !w.position.valid() ||
		(w.mode != CandidateFixtureDirectPath && w.mode != CandidateFixturePositionalIndexedPath) ||
		len(w.owners) != len(w.verified) || uint64(len(w.verified)) != w.position.Sequence+1 ||
		w.owners[w.position.Anchor] != w.anchor ||
		!candidateScaleReceiptLocator(&w.anchor, w.position.Anchor, CandidateFixtureAnchorControl) ||
		!candidateScaleReceiptLocator(&w.snapshot, w.position.Anchor, CandidateFixtureSnapshotRoot) {
		return false
	}
	a := w.verified[w.position.Anchor]
	return a.valid() && a.ref == w.position.Anchor && a.body.Seq == w.position.Sequence && a.body.Workspace == w.position.Workspace && a.body.Scope == w.position.Scope && a.grant.ref == w.position.Grant && a.grant.root.ref == w.position.Root && a.grant.body.Authority == w.position.Device && a.grant.body.Term == w.position.Term
}

// CandidateScaleMemberWriterInput contains only public exact genesis
// and Grant locators, own identity and typed requested edits. The
// expected position is the accepted authority Anchor, not a local own
// pin or provider discovery assertion. No authority private input.
type CandidateScaleMemberWriterInput struct {
	Genesis     nextwire.RecordRef
	Root, Grant CandidateFixtureLocator
	Witness     *CandidateScaleMemberWriterWitness
	Expected    CandidatePinValue
	Device      nextwire.DeviceID
	Identity    *agefile.HybridIdentity
	Selected    []CandidateFixtureLocator
	Edits       []CandidateMemberEdit
}

func (in *CandidateScaleMemberWriterInput) checkPosition() error {
	if in == nil || !in.Witness.valid() || in.Identity == nil || in.Device == (nextwire.DeviceID{}) || in.Device == in.Witness.position.Device {
		return artifact.ErrInvalid
	}
	p := &in.Witness.position
	if in.Expected != *p || in.Genesis != p.Root || !candidateScaleReceiptLocator(&in.Root, p.Root, CandidateFixtureRootRecord) || !candidateScaleReceiptLocator(&in.Grant, p.Grant, CandidateFixtureGrantRecord) {
		return ErrCandidatePinIdentity
	}
	return nil
}

func (in *CandidateScaleMemberWriterInput) check(b CandidateCreationBudget) error {
	if err := in.checkPosition(); err != nil {
		return err
	}
	return candidateMemberPlanInput(in.Selected, in.Edits, b)
}

// PrepareCandidateScaleMemberCommit independently reopens the actual
// current exact signed Root/Grant/Anchor and own recipient role using
// only the public verified chain context, then shares the generic
// whole-direct-Commit writer and targeted material/base proof.
// No remote write, pin/outbox or product activation.
func PrepareCandidateScaleMemberCommit(ctx context.Context, source *CandidateDeltaFixtureReader, in *CandidateScaleMemberWriterInput, signer signing.Signer, b CandidateCreationBudget) (*CandidateMemberCommitPlan, error) {
	if source == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	if err := in.check(b); err != nil {
		return nil, err
	}
	w := in.Witness
	if err := candidateValidatePublicOwnerRoutes(source, w.owners, w.verified, nil); err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*CandidateMemberCommitPlan, error) {
		reader, err := source.candidateSeriesOperation(maps.Clone(w.verified))
		if err != nil {
			return nil, err
		}
		scope, err := candidateOpenScaleMemberScope(ctx, reader, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		return candidateAuthorMemberCurrent(ctx, reader, scope, &w.snapshot, in.Selected, in.Edits, signer, b)
	})
}

// Reopen actual current member scope only after the caller validated
// its own exact accepted witness/position. Never asserts an authority.
func candidateOpenScaleMemberScope(ctx context.Context, reader candidateObjectReader, in *CandidateScaleMemberWriterInput, b CandidateFixtureBudget) (*candidateAuthenticatedScope, error) {
	w := in.Witness
	public := &CandidateFixtureInput{Genesis: in.Genesis, Root: in.Root, Grant: in.Grant, Anchor: w.anchor, Snapshot: w.snapshot, Device: in.Device, PathMode: w.mode}
	trust, err := checkCandidatePublicTrustAtSequence(ctx, reader, public, w.position.Sequence, b)
	if err != nil {
		return nil, err
	}
	p := &w.position
	if trust.anchor.ref != p.Anchor || trust.grant.ref != p.Grant || trust.grant.root.ref != p.Root || trust.grant.body.Term != p.Term || trust.grant.body.Authority != p.Device || trust.anchor.body.Workspace != p.Workspace || trust.anchor.body.Scope != p.Scope {
		return nil, ErrCandidatePinIdentity
	}
	return candidateOpenTransitionScope(ctx, reader, trust, in.Identity, b)
}
