package nexttrust

import (
	"bytes"
	"context"
	"crypto/sha512"
	"errors"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

const candidateIssuanceKind = "enbu.next.issuance.candidate"
const candidateMembershipIssuanceKind = "enbu.next.membership-issuance.candidate"
const candidateScaleDeviceIssuanceKind = "enbu.next.scale-device-issuance.candidate"
const candidateScaleOrdinaryIssuanceKind = "enbu.next.scale-ordinary-issuance.candidate"
const candidateScaleIssuanceKind = "enbu.next.scale-issuance.candidate"
const MaxCandidateIssuanceBytes = 64 << 20

var ErrCandidateIssuanceConflict = errors.New("candidate issuance exact pending plan differs")
var ErrCandidateIssuanceInventory = errors.New("candidate issuance contains unverified objects")

type candidateIssuanceRoot struct {
	_       struct{} `cbor:",toarray"`
	Role    CandidateFixtureRole
	Owner   nextwire.RecordRef
	Objects [][]byte
}
type candidateIssuanceBody struct {
	_           struct{} `cbor:",toarray"`
	Kind        string
	Version     uint64
	Prior, Next CandidatePinValue
	Roots       []candidateIssuanceRoot
}

// CandidateIssuance is opaque local pending bytes, not an authority proof.
// Decode cannot authorize publication. Recovery must independently verify
// signatures, ciphertexts, complete exact inventory and the prior receipt.
type CandidateIssuance struct {
	body              candidateIssuanceBody
	wire              []byte
	selection         candidateDeviceSelection
	ordinarySelection candidateOrdinarySelection
	cut               CandidateFixtureCut
	reader            *CandidateFixtureReader
}

// VerifiedCandidateIssuance is usable only after complete readback against
// the actual prior context. It is isolated candidate proof, not durable
// publication, newest-head authorization, or a normative protocol record.
type VerifiedCandidateIssuance struct {
	issuance *CandidateIssuance
}

func (p *VerifiedCandidateIssuance) Wire() ([]byte, error) {
	if p == nil || p.issuance == nil {
		return nil, artifact.ErrInvalid
	}
	return p.issuance.Wire(), nil
}
func (p *VerifiedCandidateIssuance) Positions() (CandidatePinValue, CandidatePinValue, error) {
	if p == nil || p.issuance == nil {
		return CandidatePinValue{}, CandidatePinValue{}, artifact.ErrInvalid
	}
	a, b := p.issuance.Positions()
	return a, b, nil
}
func (p *CandidateIssuance) Wire() []byte {
	if p == nil {
		return nil
	}
	return bytes.Clone(p.wire)
}
func (p *CandidateIssuance) Positions() (CandidatePinValue, CandidatePinValue) {
	if p == nil {
		return CandidatePinValue{}, CandidatePinValue{}
	}
	return p.body.Prior, p.body.Next
}
func (p *VerifiedCandidateIssuance) Plan() (*CandidateCutPlan, error) {
	if p == nil || p.issuance == nil {
		return nil, artifact.ErrInvalid
	}
	x := p.issuance
	bundles := make([]CandidateFixtureBundle, len(x.body.Roots))
	for i := range x.body.Roots {
		r := &x.body.Roots[i]
		bundles[i] = CandidateFixtureBundle{Role: r.Role, Owner: r.Owner, Objects: make([][]byte, len(r.Objects))}
		for j, raw := range r.Objects {
			bundles[i].Objects[j] = bytes.Clone(raw)
		}
	}
	return &CandidateCutPlan{Cut: x.cut, Bundles: bundles}, nil
}

func checkIssuanceLimit(limit int) error {
	if limit <= sha512.Size384 || limit > MaxCandidateIssuanceBytes {
		return nextwire.ErrPayloadBudget
	}
	return nil
}

// PrepareCandidateIssuance verifies the exact authored plan before staging.
// The independently verified genesis receipt is required; a raw pin value,
// unchecked signing claim, or caller-supplied object map alone is insufficient.
func PrepareCandidateIssuance(ctx context.Context, base *CandidateFixtureReader, input *CandidateFirstCutInput, plan *CandidateFirstCutPlan, prior *CandidatePinReceipt, budget CandidateFixtureBudget, limit int) (*VerifiedCandidateIssuance, error) {
	if !prior.valid() || prior.value.Sequence != 0 {
		return nil, artifact.ErrInvalid
	}
	pending, err := encodeCandidateIssuance(plan, prior, limit)
	if err != nil {
		return nil, err
	}
	return VerifyRecoveredCandidateIssuance(ctx, base, input, pending, prior, budget)
}

// PrepareCandidateSecondIssuance uses the same exact local wire and
// inventory audit at the actual verified seq1 predecessor.
func PrepareCandidateSecondIssuance(ctx context.Context, base *CandidateFixtureReader, input *CandidateSecondCutInput, plan *CandidateCutPlan, prior *CandidatePinReceipt, budget CandidateFixtureBudget, limit int) (*VerifiedCandidateIssuance, error) {
	if !prior.valid() || prior.value.Sequence != 1 {
		return nil, artifact.ErrInvalid
	}
	pending, err := encodeCandidateIssuance(plan, prior, limit)
	if err != nil {
		return nil, err
	}
	return VerifyRecoveredCandidateSecondIssuance(ctx, base, input, pending, prior, budget)
}
func encodeCandidateIssuance(plan *CandidateCutPlan, prior *CandidatePinReceipt, limit int) (*CandidateIssuance, error) {
	return encodeCandidateIssuanceKind(plan, prior, limit, candidateIssuanceKind, 1)
}
func encodeCandidateMembershipIssuance(plan *CandidateCutPlan, prior *CandidatePinReceipt, limit int) (*CandidateIssuance, error) {
	return encodeCandidateIssuanceKind(plan, prior, limit, candidateMembershipIssuanceKind, 2)
}
func encodeCandidateIssuanceKind(plan *CandidateCutPlan, prior *CandidatePinReceipt, limit int, kind string, version uint64) (*CandidateIssuance, error) {
	if !prior.valid() {
		return nil, artifact.ErrInvalid
	}
	return encodeCandidateIssuanceValue(plan, &prior.value, limit, kind, version)
}
func encodeCandidateIssuanceValue(plan *CandidateCutPlan, prior *CandidatePinValue, limit int, kind string, version uint64) (*CandidateIssuance, error) {
	return encodeCandidateIssuanceWithSelection(plan, prior, limit, kind, version, candidateDeviceSelection{})
}
func encodeCandidateIssuanceWithSelection(plan *CandidateCutPlan, prior *CandidatePinValue, limit int, kind string, version uint64, selection candidateDeviceSelection) (*CandidateIssuance, error) {
	return encodeCandidateIssuanceWithSelections(plan, prior, limit, kind, version, selection, candidateOrdinarySelection{})
}
func encodeCandidateIssuanceWithSelections(plan *CandidateCutPlan, prior *CandidatePinValue, limit int, kind string, version uint64, selection candidateDeviceSelection, ordinarySelection candidateOrdinarySelection) (*CandidateIssuance, error) {
	if selection != (candidateDeviceSelection{}) && (kind != candidateScaleDeviceIssuanceKind || version != 4) || ordinarySelection != (candidateOrdinarySelection{}) && (kind != candidateScaleOrdinaryIssuanceKind || version != 5) {
		return nil, ErrCandidateIssuanceConflict
	}

	if err := checkIssuanceLimit(limit); err != nil {
		return nil, err
	}
	if plan == nil || !prior.valid() {
		return nil, artifact.ErrInvalid
	}
	next := *prior
	next.Sequence++
	next.Anchor = plan.Cut.Anchor.Owner
	body := candidateIssuanceBody{Kind: kind, Version: version, Prior: *prior, Next: next, Roots: make([]candidateIssuanceRoot, len(plan.Bundles))}
	if len(plan.Bundles) != 3 {
		return nil, ErrCandidateIssuanceInventory
	}
	remaining, count := limit-sha512.Size384, 4096
	for i := range plan.Bundles {
		r := &plan.Bundles[i]
		if len(r.Objects) > count {
			return nil, nextwire.ErrPayloadBudget
		}
		count -= len(r.Objects)
		for _, raw := range r.Objects {
			if len(raw) > remaining {
				return nil, nextwire.ErrPayloadBudget
			}
			remaining -= len(raw)
		}
		body.Roots[i] = candidateIssuanceRoot{Role: r.Role, Owner: r.Owner, Objects: r.Objects}
	}
	var raw []byte
	var err error
	if kind == candidateScaleDeviceIssuanceKind && version == 4 {
		raw, err = artifact.EncodeBounded(&candidateDeviceIssuanceBody{Body: body, Selection: selection}, limit-sha512.Size384)
	} else if kind == candidateScaleOrdinaryIssuanceKind && version == 5 {
		raw, err = artifact.EncodeBounded(&candidateOrdinaryIssuanceBody{Body: body, Selection: ordinarySelection}, limit-sha512.Size384)
	} else {
		raw, err = artifact.EncodeBounded(&body, limit-sha512.Size384)
	}
	if err != nil {
		return nil, err
	}
	digest := sha512.Sum384(raw)
	wire := append(digest[:], raw...)
	pending, err := DecodeCandidateIssuance(wire, limit)
	if err != nil {
		return nil, err
	}
	if pending.cut != plan.Cut {
		return nil, ErrReference
	}
	return pending, nil
}

// DecodeCandidateIssuance validates local corruption/format and reconstructs
// exact fixture root locators. Its checksum is not a disk authentication MAC.
func DecodeCandidateIssuance(wire []byte, limit int) (*CandidateIssuance, error) {
	if err := checkIssuanceLimit(limit); err != nil {
		return nil, err
	}
	if len(wire) <= sha512.Size384 || len(wire) > limit {
		return nil, nextwire.ErrPayloadBudget
	}
	raw := wire[sha512.Size384:]
	h := sha512.Sum384(raw)
	if !bytes.Equal(h[:], wire[:sha512.Size384]) {
		return nil, artifact.ErrInvalid
	}
	decoded, err := decodeCandidateIssuanceEnvelope(raw, limit-sha512.Size384)
	if err != nil {
		return nil, err
	}
	body := &decoded.body
	selection, ordinarySelection := decoded.selection, decoded.ordinarySelection
	ordinary := body.Kind == candidateIssuanceKind && body.Version == 1
	membership := body.Kind == candidateMembershipIssuanceKind && body.Version == 2
	scale := body.Kind == candidateScaleIssuanceKind && body.Version == 3
	device := body.Kind == candidateScaleDeviceIssuanceKind && body.Version == 4 && selection != (candidateDeviceSelection{})
	scaleOrdinary := body.Kind == candidateScaleOrdinaryIssuanceKind && body.Version == 5 && ordinarySelection != (candidateOrdinarySelection{})
	if !ordinary && !membership && !scale && !device && !scaleOrdinary || !body.Prior.valid() || !body.Next.valid() ||
		body.Prior.Sequence+1 != body.Next.Sequence || !sameCandidatePinIdentity(&body.Prior, &body.Next) ||
		body.Prior.Anchor == body.Next.Anchor || len(body.Roots) != 3 {
		return nil, artifact.ErrInvalid
	}
	roles := []CandidateFixtureRole{CandidateFixtureAnchorControl, CandidateFixtureSnapshotRoot, CandidateFixtureCoverageRoot}
	bundles := make([]CandidateFixtureBundle, 3)
	for i := range body.Roots {
		r := &body.Roots[i]
		if r.Role != roles[i] || r.Owner != body.Next.Anchor || len(r.Objects) == 0 ||
			(i == 2 && len(r.Objects) != 1) || ((ordinary || scaleOrdinary) && i == 0 && len(r.Objects) != 1) {
			return nil, ErrCandidateIssuanceInventory
		}
		bundles[i] = CandidateFixtureBundle{Role: r.Role, Owner: r.Owner, Objects: r.Objects}
	}
	reader, locs, err := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: 4096, MaxBytes: limit})
	if err != nil {
		return nil, err
	}
	return &CandidateIssuance{body: *body, selection: selection, ordinarySelection: ordinarySelection, wire: bytes.Clone(wire), cut: CandidateFixtureCut{Anchor: locs[0], Snapshot: locs[1], Coverage: locs[2]}, reader: reader}, nil
}

type candidateDecodedIssuance struct {
	body              candidateIssuanceBody
	selection         candidateDeviceSelection
	ordinarySelection candidateOrdinarySelection
}

func decodeCandidateIssuanceEnvelope(raw []byte, limit int) (*candidateDecodedIssuance, error) {
	out := new(candidateDecodedIssuance)
	if err := artifact.DecodeBounded(raw, &out.body, limit); err == nil {
		return out, nil
	}
	// Existing v4 and distinct local v5 have the same two-field envelope
	// shape and checksum size. Their admissible kinds and digest types
	// remain strictly disjoint; legacy unwrapped v1-3 is unchanged.
	var wrapped candidateDeviceIssuanceBody
	if err := artifact.DecodeBounded(raw, &wrapped, limit); err != nil {
		return nil, err
	}
	if wrapped.Selection == (candidateDeviceSelection{}) {
		return nil, artifact.ErrInvalid
	}
	out.body = wrapped.Body
	switch {
	case out.body.Kind == candidateScaleDeviceIssuanceKind && out.body.Version == 4:
		out.selection = wrapped.Selection
	case out.body.Kind == candidateScaleOrdinaryIssuanceKind && out.body.Version == 5:
		out.ordinarySelection = candidateOrdinarySelection(wrapped.Selection)
	default:
		return nil, artifact.ErrInvalid
	}
	return out, nil
}
