package nexttrust

import (
	"context"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CandidateMembershipMode describes an explicit local authority
// transition. Recipient possession/readability is distinct evidence.
type CandidateMembershipMode uint8

const (
	CandidateMembershipReaderAdmission CandidateMembershipMode = iota + 1
	CandidateMembershipWriterPromotion
	CandidateMembershipReaderRemoval
	CandidateMembershipMaterialRekey
)

type CandidateMembershipChange struct {
	Mode             CandidateMembershipMode
	Participant      nextwire.DeviceID
	ExpectedApproval nextwire.ApprovalID
	Join             *CandidateReaderApproval
	Commits          []CandidateFixtureLocator
	RekeyVersions    []nextwire.VersionID
}
type candidateMembershipPin struct {
	anchors    []nextwire.RecordRef
	generation uint64
	leaves     map[nextwire.DeviceID]nextwire.ObjectID
	rekey      *candidateMembershipRekeyState
	history    []candidateMembershipHistoryPage
}
type candidateMembershipHistoryPage struct {
	id         nextwire.ObjectID
	size       int
	generation uint64
}

func (p *candidateMembershipPin) valid(r *CandidatePinReceipt) bool {
	if p == nil || p.generation < 1 || uint64(len(p.anchors)) != r.value.Sequence+1 ||
		p.anchors[len(p.anchors)-1] != r.value.Anchor || p.anchors[len(p.anchors)-2] != r.prior.Anchor || r.cut.Anchor.Owner != r.value.Anchor ||
		len(p.history) > CandidateBoundedHistoryLimit || len(p.leaves) == 0 || len(p.leaves) > 4 || !p.rekey.valid() {
		return false
	}
	remaining := candidateBoundedHistoryMaxBytes
	for i := range p.history {
		h := &p.history[i]
		if h.id == (nextwire.ObjectID{}) || h.size <= 0 || h.size > remaining || h.generation < 1 || h.generation > p.generation {
			return false
		}
		remaining -= h.size
	}
	return true
}

// MembershipValue exposes no plaintext, keys, recipient identity, or
// caller-supplied membership assertion.
func (r *CandidatePinReceipt) MembershipValue() (CandidatePinValue, error) {
	if !r.valid() || r.membership == nil {
		return CandidatePinValue{}, artifact.ErrInvalid
	}
	return r.value, nil
}

// MembershipRekeyPending is an observation from actual verified current
// state. It is not durable rekey completion or a deletion permission.
func (r *CandidatePinReceipt) MembershipRekeyPending() (bool, error) {
	if !r.valid() || r.membership == nil {
		return false, artifact.ErrInvalid
	}
	return r.membership.rekey.pending(), nil
}

func (r *CandidatePinReceipt) MembershipRekeyProgress() (CandidateMembershipRekeyProgress, error) {
	if !r.valid() || r.membership == nil {
		return CandidateMembershipRekeyProgress{}, artifact.ErrInvalid
	}
	p := r.membership.rekey
	if p == nil {
		return CandidateMembershipRekeyProgress{}, nil
	}
	return CandidateMembershipRekeyProgress{Total: p.total, Remaining: len(p.remaining)}, nil
}

// VerifyCandidateMembershipPin requires a real live prior pin receipt.
// It checks the authority's signed authorization, exact new state and
// all current material owned by this bounded fixture. It never needs
// a member private key, nor claims recipient possession from a seal.
func VerifyCandidateMembershipPin(ctx context.Context, source *CandidateFixtureOCIReader, initial *CandidateFixtureInput, initialCoverage *CandidateFixtureLocator, prior *CandidatePinReceipt, change *CandidateMembershipChange, cut *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidatePinReceipt, error) {
	if source == nil || initial == nil || initialCoverage == nil || !prior.valid() || change == nil || cut == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidatePinReceipt, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		old, err := candidateOpenMembershipPrior(ctx, reader, initial, initialCoverage, prior, b)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		checked, err := candidateCheckMembershipStep(ctx, reader, old, initial, change, cut, b)
		if err != nil {
			return nil, err
		}
		defer checked.scope.close()
		return candidateMakeMembershipReceipt(prior, old, checked, cut)
	})
}

type candidateMembershipContext struct {
	scope               *candidateAuthenticatedScope
	snapshot            *candidateAuthenticatedSnapshot
	snapshotRoot        CandidateFixtureLocator
	anchors             []nextwire.RecordRef
	history             []candidateMembershipHistoryPage
	layout              *candidateMembershipLayoutResult
	rekey               *candidateMembershipRekeyState
	retiredScaleDevices map[nextwire.DeviceID]bool
	scaleOwners         []CandidateFixtureLocator
}

func candidateMakeMembershipReceipt(prior *CandidatePinReceipt, old, next *candidateMembershipContext, cut *CandidateFixtureCut) (*CandidatePinReceipt, error) {
	a := next.scope.trust.anchor
	if old.scope.trust.anchor.ref != prior.value.Anchor || cut.Anchor.Owner != a.ref || a.body.Previous == nil || *a.body.Previous != old.scope.trust.anchor.ref || a.body.Seq != prior.value.Sequence+1 {
		return nil, ErrLink
	}
	v := prior.value
	v.Anchor = a.ref
	v.Sequence = a.body.Seq
	state := &candidateMembershipPin{anchors: append(slices.Clone(old.anchors), a.ref), generation: a.body.Keys.Generation, history: slices.Clone(next.history), leaves: maps.Clone(next.layout.leaves), rekey: next.rekey.clone()}
	r := &CandidatePinReceipt{proof: candidatePinSuccessor, value: v, prior: prior.value, cut: *cut, membership: state}
	if !r.valid() {
		return nil, artifact.ErrInvalid
	}
	return r, nil
}
