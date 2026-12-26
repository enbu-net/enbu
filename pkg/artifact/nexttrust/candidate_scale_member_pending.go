package nexttrust

import (
	"bytes"
	"context"
	"crypto/mldsa"
	"crypto/sha512"
	"maps"
	"slices"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

const MaxCandidateMemberPendingBytes = 64 << 20
const candidateMemberPendingDomain = "enbu.next.local-member-pending.v1"
const candidateMemberPendingVersion = 1
const candidateMemberPendingSignatureBytes = mldsa.MLDSA87SignatureSize + 64

// Separate local canonical schema; no change to normative protocol or
// authority v1–5 issuance. Sign compact canonical transcript with the
// SHA384 digest of the entire canonical ciphertext body, no new crypto.
type candidateMemberPendingBody struct {
	_                             struct{} `cbor:",toarray"`
	Version                       uint64
	Position                      CandidatePinValue
	Device                        nextwire.DeviceID
	Mode                          CandidateFixturePathMode
	Root, Grant, Anchor, Snapshot candidateLocalCheckpointLocator
	Owners                        []candidateLocalCheckpointOwner
	Selected                      []candidateLocalCheckpointLocator
	Commit                        candidateLocalCheckpointLocator
	Objects                       [][]byte
}
type candidateMemberPendingTranscript struct {
	_          struct{} `cbor:",toarray"`
	Version    uint64
	BodyDigest [sha512.Size384]byte
}
type candidateMemberPendingFrame struct {
	_               struct{} `cbor:",toarray"`
	Body, Signature []byte
}

// VerifiedCandidateMemberPending is a current independently checked
// signed local intent, not decoded observation or completed publication.
// It contains only ciphertext and exact public refs, no raw key,
// member identity secret, clear artifact IDs/names or authority pin.
type VerifiedCandidateMemberPending struct {
	wire     []byte
	prepared *PreparedScaleMemberPublication
}

func (p *VerifiedCandidateMemberPending) Wire() ([]byte, error) {
	if p == nil || !p.prepared.valid() || len(p.wire) == 0 {
		return nil, artifact.ErrInvalid
	}
	return bytes.Clone(p.wire), nil
}
func (p *VerifiedCandidateMemberPending) Prepared() (*PreparedScaleMemberPublication, error) {
	if p == nil || !p.prepared.valid() || len(p.wire) == 0 {
		return nil, artifact.ErrInvalid
	}
	return p.prepared, nil
}

func candidateMemberPendingLimit(limit int) bool {
	return limit > 0 && limit <= MaxCandidateMemberPendingBytes
}
func candidateMemberPendingTranscriptBytes(raw []byte) ([]byte, error) {
	return artifact.EncodeBounded(&candidateMemberPendingTranscript{Version: candidateMemberPendingVersion, BodyDigest: sha512.Sum384(raw)}, 256)
}

func candidateCreateMemberPendingBody(p *PreparedScaleMemberPublication, w *CandidateScaleMemberWriterWitness) (*candidateMemberPendingBody, error) {
	if !p.valid() || !w.valid() || !maps.Equal(p.owners, w.owners) || p.position != w.position {
		return nil, artifact.ErrInvalid
	}
	body := &candidateMemberPendingBody{Version: candidateMemberPendingVersion, Position: p.position, Device: p.device, Mode: p.mode, Root: candidateLocalLocator(&p.root), Grant: candidateLocalLocator(&p.grant), Anchor: candidateLocalLocator(&p.anchor), Snapshot: candidateLocalLocator(&p.snapshot), Owners: make([]candidateLocalCheckpointOwner, len(p.owners)), Selected: make([]candidateLocalCheckpointLocator, 0, len(p.selected)), Commit: candidateLocalLocator(&p.plan.Locator), Objects: cloneMemberPublicationBundle(&p.plan.Bundle).Objects}
	for ref := range p.owners {
		loc := p.owners[ref]
		proof := w.verified[ref]
		if !proof.valid() || proof.body.Seq >= uint64(len(body.Owners)) {
			return nil, ErrReference
		}
		body.Owners[proof.body.Seq] = candidateLocalCheckpointOwner{Sequence: proof.body.Seq, Location: candidateLocalLocator(&loc)}
	}
	selected := slices.Clone(p.selected)
	sort.Slice(selected, func(i, j int) bool {
		return bytes.Compare(selected[i].Owner.Statement[:], selected[j].Owner.Statement[:]) < 0
	})
	for i := range selected {
		body.Selected = append(body.Selected, candidateLocalLocator(&selected[i]))
	}
	if err := candidateCheckMemberPendingBody(body); err != nil {
		return nil, err
	}
	return body, nil
}

// SignCandidateMemberPending binds exact ciphertext and original
// selected-root set to the actual existing own member signer. This is
// one additional local intent signature before stage; no new signature
// on any retry. Full actual prepared check precedes signing.
func SignCandidateMemberPending(ctx context.Context, source *CandidateDeltaFixtureReader, a *CandidateScaleMemberPublicationAccess, p *PreparedScaleMemberPublication, signer signing.Signer, b CandidateCreationBudget, limit int) (*VerifiedCandidateMemberPending, error) {
	if source == nil || signer == nil || !candidateMemberPendingLimit(limit) {
		return nil, artifact.ErrInvalid
	}
	if err := CheckPreparedScaleMemberPublication(ctx, source, a, p, b); err != nil {
		return nil, err
	}
	body, err := candidateCreateMemberPendingBody(p, a.Witness)
	if err != nil {
		return nil, err
	}
	raw, err := artifact.EncodeBounded(body, limit)
	if err != nil {
		return nil, err
	}
	if _, err = artifact.EncodeBounded(&candidateMemberPendingFrame{Body: raw, Signature: make([]byte, candidateMemberPendingSignatureBytes)}, limit); err != nil {
		return nil, err
	}
	transcript, err := candidateMemberPendingTranscriptBytes(raw)
	if err != nil {
		return nil, err
	}
	return secretmem.Run(func() (*VerifiedCandidateMemberPending, error) {
		scope, err := candidateOpenMemberPendingScope(ctx, source, a, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer scope.close()
		role := scope.roles[p.device]
		if role == nil || !signer.Public().Equal(role.card.Key) {
			return nil, artifact.ErrAuthority
		}
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		sig, err := signer.Sign(candidateMemberPendingDomain, transcript)
		if err != nil {
			return nil, err
		}
		if len(sig) != candidateMemberPendingSignatureBytes {
			return nil, artifact.ErrInvalid
		}
		if err = signing.Verify(role.card.Key, candidateMemberPendingDomain, transcript, sig); err != nil {
			return nil, err
		}
		wire, err := artifact.EncodeBounded(&candidateMemberPendingFrame{Body: raw, Signature: sig}, limit)
		if err != nil {
			return nil, err
		}
		normalized := *p
		normalized.selected = make([]CandidateFixtureLocator, len(body.Selected))
		for i := range body.Selected {
			normalized.selected[i] = body.Selected[i].locator()
		}
		return &VerifiedCandidateMemberPending{wire: wire, prepared: &normalized}, nil
	})
}

func candidateCheckMemberPendingBody(body *candidateMemberPendingBody) error {
	if body == nil || body.Version != candidateMemberPendingVersion || !body.Position.valid() || body.Device == (nextwire.DeviceID{}) || body.Device == body.Position.Device ||
		(body.Mode != CandidateFixtureDirectPath && body.Mode != CandidateFixturePositionalIndexedPath) ||
		len(body.Owners) == 0 || len(body.Owners) > CandidateBoundedHistoryLimit+1 || uint64(len(body.Owners)) != body.Position.Sequence+1 ||
		body.Selected == nil || len(body.Selected) > 4096 || len(body.Objects) < 2 || len(body.Objects) > 4096 {
		return artifact.ErrInvalid
	}
	root, grant, anchor, snapshot, commit := body.Root.locator(), body.Grant.locator(), body.Anchor.locator(), body.Snapshot.locator(), body.Commit.locator()
	if !candidateScaleReceiptLocator(&root, body.Position.Root, CandidateFixtureRootRecord) || !candidateScaleReceiptLocator(&grant, body.Position.Grant, CandidateFixtureGrantRecord) || !candidateScaleReceiptLocator(&anchor, body.Position.Anchor, CandidateFixtureAnchorControl) || !candidateScaleReceiptLocator(&snapshot, body.Position.Anchor, CandidateFixtureSnapshotRoot) || commit.Owner.Statement == (nextwire.StatementID{}) || commit.Owner.Object == (nextwire.ObjectID{}) ||
		!candidateScaleReceiptLocator(&commit, commit.Owner, CandidateFixtureCommitRoot) || body.Owners[len(body.Owners)-1].Location != body.Anchor {
		return ErrReference
	}
	seen := make(map[nextwire.RecordRef]bool, len(body.Owners))
	for i := range body.Owners {
		o := &body.Owners[i]
		loc := o.Location.locator()
		if o.Sequence != uint64(i) || loc.Owner.Statement == (nextwire.StatementID{}) || loc.Owner.Object == (nextwire.ObjectID{}) || seen[loc.Owner] || !candidateScaleReceiptLocator(&loc, loc.Owner, CandidateFixtureAnchorControl) {
			return ErrReference
		}
		seen[loc.Owner] = true
	}
	for i := range body.Selected {
		loc := body.Selected[i].locator()
		if loc.Owner.Statement == (nextwire.StatementID{}) || loc.Owner.Object == (nextwire.ObjectID{}) || !candidateScaleReceiptLocator(&loc, loc.Owner, CandidateFixtureCommitRoot) || loc.Owner.Statement == commit.Owner.Statement || i > 0 && bytes.Compare(body.Selected[i-1].Owner.Statement[:], loc.Owner.Statement[:]) >= 0 {
			return ErrReference
		}
	}
	for _, raw := range body.Objects {
		if len(raw) == 0 {
			return artifact.ErrInvalid
		}
	}
	return nil
}

func decodeCandidateMemberPending(wire []byte, limit int) (*candidateMemberPendingFrame, *candidateMemberPendingBody, error) {
	if !candidateMemberPendingLimit(limit) || len(wire) == 0 || len(wire) > limit {
		return nil, nil, artifact.ErrInvalid
	}
	var frame candidateMemberPendingFrame
	if err := artifact.DecodeBounded(wire, &frame, limit); err != nil {
		return nil, nil, err
	}
	if len(frame.Body) == 0 || len(frame.Signature) != candidateMemberPendingSignatureBytes {
		return nil, nil, artifact.ErrInvalid
	}
	var body candidateMemberPendingBody
	if err := artifact.DecodeBounded(frame.Body, &body, limit); err != nil {
		return nil, nil, err
	}
	if err := candidateCheckMemberPendingBody(&body); err != nil {
		return nil, nil, err
	}
	return &frame, &body, nil
}
