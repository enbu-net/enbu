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
	body   candidateIssuanceBody
	wire   []byte
	cut    CandidateFixtureCut
	reader *CandidateFixtureReader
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
func (p *VerifiedCandidateIssuance) Plan() (*CandidateFirstCutPlan, error) {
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
	return &CandidateFirstCutPlan{Cut: x.cut, Bundles: bundles}, nil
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
	if err := checkIssuanceLimit(limit); err != nil {
		return nil, err
	}
	if plan == nil || !prior.valid() || prior.proof != candidatePinGenesis {
		return nil, artifact.ErrInvalid
	}
	next := prior.value
	next.Sequence = 1
	next.Anchor = plan.Cut.Anchor.Owner
	body := candidateIssuanceBody{Kind: candidateIssuanceKind, Version: 1, Prior: prior.value, Next: next, Roots: make([]candidateIssuanceRoot, len(plan.Bundles))}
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
	raw, err := artifact.EncodeBounded(&body, limit-sha512.Size384)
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
	return VerifyRecoveredCandidateIssuance(ctx, base, input, pending, prior, budget)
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
	var body candidateIssuanceBody
	if err := artifact.DecodeBounded(raw, &body, limit-sha512.Size384); err != nil {
		return nil, err
	}
	if body.Kind != candidateIssuanceKind || body.Version != 1 || !body.Prior.valid() || !body.Next.valid() ||
		body.Prior.Sequence != 0 || body.Next.Sequence != 1 || !sameCandidatePinIdentity(&body.Prior, &body.Next) ||
		body.Prior.Anchor == body.Next.Anchor || len(body.Roots) != 3 {
		return nil, artifact.ErrInvalid
	}
	roles := []CandidateFixtureRole{CandidateFixtureAnchorControl, CandidateFixtureSnapshotRoot, CandidateFixtureCoverageRoot}
	bundles := make([]CandidateFixtureBundle, 3)
	for i := range body.Roots {
		r := &body.Roots[i]
		if r.Role != roles[i] || r.Owner != body.Next.Anchor || len(r.Objects) == 0 ||
			(i != 1 && len(r.Objects) != 1) {
			return nil, ErrCandidateIssuanceInventory
		}
		bundles[i] = CandidateFixtureBundle{Role: r.Role, Owner: r.Owner, Objects: r.Objects}
	}
	reader, locs, err := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: 4096, MaxBytes: limit})
	if err != nil {
		return nil, err
	}
	return &CandidateIssuance{body: body, wire: bytes.Clone(wire), cut: CandidateFixtureCut{Anchor: locs[0], Snapshot: locs[1], Coverage: locs[2]}, reader: reader}, nil
}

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
	if base == nil || input == nil || pending == nil || pending.reader == nil || !prior.valid() || prior.proof != candidatePinGenesis ||
		pending.body.Prior != prior.value {
		return nil, artifact.ErrInvalid
	}
	obs, err := CheckCandidateGenesis(ctx, base, &input.Initial, &input.InitialCoverage, budget)
	if err != nil {
		return nil, err
	}
	p := CandidatePinValue{Workspace: obs.Workspace, Scope: obs.Scope, Device: obs.Device, Root: obs.Genesis, Grant: input.Initial.Grant.Owner, Anchor: obs.Anchor, Term: 1, Sequence: 0}
	if p != prior.value {
		return nil, ErrCandidatePinIdentity
	}
	source, err := base.candidateOperation()
	if err != nil {
		return nil, err
	}
	r := &issuanceAuditReader{base: source, pending: pending.reader, seen: make(map[CandidateFixtureLocator]map[nextwire.ObjectID]bool)}
	got, err := CheckCandidateFirstCut(ctx, r, input, &pending.cut, budget)
	if err != nil {
		return nil, err
	}
	if got.Anchor != pending.body.Next.Anchor {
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
	return p != nil && r.valid() && r.proof == candidatePinFirstCut && r.prior == p.body.Prior &&
		r.value == p.body.Next && r.cut == p.cut
}
