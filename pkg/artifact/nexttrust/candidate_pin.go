package nexttrust

import (
	"context"
	"errors"
	"math"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// CandidatePinValue records only exact public identities of the
// isolated initial/first-cut protocol proof. It contains no raw key,
// plaintext, data state or provider credential.
type CandidatePinValue struct {
	_                   struct{} `cbor:",toarray"`
	Workspace           nextwire.WorkspaceID
	Scope               nextwire.ScopeID
	Device              nextwire.DeviceID
	Root, Grant, Anchor nextwire.RecordRef
	Term, Sequence      uint64
}

const candidatePinKind = "enbu.next.pin.candidate"

type CandidatePinState struct {
	_               struct{} `cbor:",toarray"`
	Kind            string
	Version         uint64
	LocalGeneration uint64
	Value           CandidatePinValue
}
type candidatePinProof uint8

const (
	candidatePinGenesis candidatePinProof = iota + 1
	candidatePinSuccessor
)

// CandidatePinReceipt is opaque: only actual checked candidate OCI
// readback creates one. It is not a production newest-pin proof or
// attestation of provider crash durability. A loaded local state or
// zero-value receipt cannot manufacture verification.
type CandidatePinReceipt struct {
	proof             candidatePinProof
	value             CandidatePinValue
	prior             CandidatePinValue
	cut               CandidateFixtureCut
	bounded           *candidateBoundedPin
	membership        *candidateMembershipPin
	scale             *candidateScaleAuthorityReceipt
	selection         candidateDeviceSelection
	ordinarySelection candidateOrdinarySelection
}

var (
	ErrCandidatePinGeneration = errors.New("candidate pin expected generation differs")
	ErrCandidatePinRollback   = errors.New("candidate pin rollback")
	ErrCandidatePinFork       = errors.New("candidate pin same-position statement fork")
	ErrCandidatePinIdentity   = errors.New("candidate pin workspace scope device or trust identity differs")
	ErrCandidatePinLink       = errors.New("candidate pin exact predecessor required")
)

func (v *CandidatePinValue) valid() bool {
	return v != nil && v.Root != (nextwire.RecordRef{}) && v.Grant != (nextwire.RecordRef{}) && v.Anchor != (nextwire.RecordRef{}) && v.Workspace == nextwire.WorkspaceID(v.Root.Statement[:16]) && v.Term == 1 && v.Sequence <= CandidateBoundedHistoryLimit
}
func (s *CandidatePinState) valid() bool {
	return s != nil && s.Kind == candidatePinKind && s.Version == 1 && s.LocalGeneration >= 1 && s.Value.valid()
}
func (r *CandidatePinReceipt) valid() bool {
	if r == nil || !r.value.valid() {
		return false
	}
	if r.ordinarySelection != (candidateOrdinarySelection{}) && (r.proof != candidatePinSuccessor || r.scale == nil || r.selection != (candidateDeviceSelection{})) {
		return false
	}
	switch r.proof {
	case candidatePinGenesis:
		return r.scale == nil && r.value.Sequence == 0 && r.prior == (CandidatePinValue{})
	case candidatePinSuccessor:
		if r.value.Sequence == 0 || !r.prior.valid() || r.prior.Sequence+1 != r.value.Sequence || !sameCandidatePinIdentity(&r.prior, &r.value) {
			return false
		}
		if r.scale != nil {
			return r.bounded == nil && r.membership == nil && r.scale.valid() && r.scale.value == r.value && r.scale.cut == r.cut && len(r.scale.anchors) > 1 && r.scale.anchors[len(r.scale.anchors)-2] == r.prior.Anchor
		}
		if r.membership != nil {
			return r.bounded == nil && r.membership.valid(r)
		}
		if r.bounded == nil {
			return r.value.Sequence <= 2
		}
		return r.bounded.valid(r)
	default:
		return false
	}
}
func sameCandidatePinIdentity(a, b *CandidatePinValue) bool {
	return a.Workspace == b.Workspace && a.Scope == b.Scope && a.Device == b.Device && a.Root == b.Root && a.Grant == b.Grant && a.Term == b.Term
}
func (r *CandidatePinReceipt) Value() (CandidatePinValue, error) {
	if !r.valid() {
		return CandidatePinValue{}, artifact.ErrInvalid
	}
	return r.value, nil
}

// VerifyCandidateGenesisPin requires exact independent OCI fixture
// readback, not just a locally authored plan. The candidate transport
// supplies untrusted bytes; nexttrust independently checks all hashes,
// signatures, roles and actual decrypted owned roots.
func VerifyCandidateGenesisPin(ctx context.Context, source *CandidateFixtureOCIReader, in *CandidateFixtureInput, coverage *CandidateFixtureLocator, b CandidateFixtureBudget) (*CandidatePinReceipt, error) {
	if source == nil {
		return nil, artifact.ErrInvalid
	}
	obs, err := CheckCandidateGenesis(ctx, source, in, coverage, b)
	if err != nil {
		return nil, err
	}
	value := CandidatePinValue{Workspace: obs.Workspace, Scope: obs.Scope, Device: obs.Device, Root: obs.Genesis, Grant: in.Grant.Owner, Anchor: obs.Anchor, Term: 1, Sequence: 0}
	r := &CandidatePinReceipt{proof: candidatePinGenesis, value: value}
	if !r.valid() {
		return nil, artifact.ErrInvalid
	}
	return r, nil
}

// VerifyCandidateFirstCutPin revalidates the exact initial genesis
// context and the signed first cut's actual owned Snapshot/Coverage,
// material and history independently read from OCI fixture storage.
func VerifyCandidateFirstCutPin(ctx context.Context, source *CandidateFixtureOCIReader, in *CandidateFirstCutInput, cut *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidatePinReceipt, error) {
	if source == nil || in == nil || cut == nil {
		return nil, artifact.ErrInvalid
	}
	old, err := VerifyCandidateGenesisPin(ctx, source, &in.Initial, &in.InitialCoverage, b)
	if err != nil {
		return nil, err
	}
	obs, err := CheckCandidateFirstCut(ctx, source, in, cut, b)
	if err != nil {
		return nil, err
	}
	return verifiedCandidateSuccessorPin(old, obs.Anchor, cut)
}

// VerifyCandidateSecondCutPin independently verifies both actual retained
// Cut contexts and their full material/history before extending the same
// opaque successor receipt chain. No raw state can mint this receipt.
func VerifyCandidateSecondCutPin(ctx context.Context, source *CandidateFixtureOCIReader, in *CandidateSecondCutInput, cut *CandidateFixtureCut, b CandidateFixtureBudget) (*CandidatePinReceipt, error) {
	if source == nil || in == nil || cut == nil {
		return nil, artifact.ErrInvalid
	}
	old, err := VerifyCandidateFirstCutPin(ctx, source, &in.Context.First, &in.Context.Previous, b)
	if err != nil {
		return nil, err
	}
	obs, err := CheckCandidateSecondCut(ctx, source, in, cut, b)
	if err != nil {
		return nil, err
	}
	return verifiedCandidateSuccessorPin(old, obs.Anchor, cut)
}
func verifiedCandidateSuccessorPin(old *CandidatePinReceipt, anchor nextwire.RecordRef, cut *CandidateFixtureCut) (*CandidatePinReceipt, error) {
	if !old.valid() || cut == nil || anchor != cut.Anchor.Owner {
		return nil, artifact.ErrInvalid
	}
	value := old.value
	value.Anchor = anchor
	value.Sequence++
	r := &CandidatePinReceipt{proof: candidatePinSuccessor, value: value, prior: old.value, cut: *cut}
	if !r.valid() {
		return nil, artifact.ErrInvalid
	}
	return r, nil
}
func EncodeCandidatePinState(s *CandidatePinState, limit int) ([]byte, error) {
	if !s.valid() {
		return nil, artifact.ErrInvalid
	}
	return artifact.EncodeBounded(s, limit)
}
func DecodeCandidatePinState(wire []byte, limit int) (*CandidatePinState, error) {
	var s CandidatePinState
	if err := artifact.DecodeBounded(wire, &s, limit); err != nil {
		return nil, err
	}
	if !s.valid() {
		return nil, artifact.ErrInvalid
	}
	return &s, nil
}

// ApplyCandidatePin is the pure compare-generation decision. Persisted
// state is local observation only, not a new verification receipt.
// Same statement with an alternate exact envelope is not called a
// fork; the candidate conservatively preserves its exact pinned ref.
func ApplyCandidatePin(current *CandidatePinState, receipt *CandidatePinReceipt, expected uint64) (*CandidatePinState, bool, error) {
	if !receipt.valid() {
		return nil, false, artifact.ErrInvalid
	}
	if current == nil {
		if expected != 0 {
			return nil, false, ErrCandidatePinGeneration
		}
		if receipt.proof != candidatePinGenesis {
			return nil, false, ErrCandidatePinLink
		}
		return &CandidatePinState{Kind: candidatePinKind, Version: 1, LocalGeneration: 1, Value: receipt.value}, true, nil
	}
	if !current.valid() {
		return nil, false, artifact.ErrInvalid
	}
	if current.LocalGeneration != expected {
		return nil, false, ErrCandidatePinGeneration
	}
	if !sameCandidatePinIdentity(&current.Value, &receipt.value) {
		return nil, false, ErrCandidatePinIdentity
	}
	if receipt.value.Sequence < current.Value.Sequence {
		return nil, false, ErrCandidatePinRollback
	}
	if receipt.value.Sequence == current.Value.Sequence {
		if receipt.value.Anchor.Statement != current.Value.Anchor.Statement {
			return nil, false, ErrCandidatePinFork
		}
		if receipt.value.Anchor != current.Value.Anchor {
			return nil, false, ErrReference
		}
		copyState := *current
		return &copyState, false, nil
	}
	if receipt.proof != candidatePinSuccessor || receipt.prior != current.Value || receipt.value.Sequence != current.Value.Sequence+1 {
		return nil, false, ErrCandidatePinLink
	}
	if current.LocalGeneration == math.MaxUint64 {
		return nil, false, ErrCandidatePinGeneration
	}
	return &CandidatePinState{Kind: candidatePinKind, Version: 1, LocalGeneration: current.LocalGeneration + 1, Value: receipt.value}, true, nil
}
