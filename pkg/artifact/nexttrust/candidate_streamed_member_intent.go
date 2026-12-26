package nexttrust

import (
	"bytes"
	"crypto/sha512"
	"slices"
	"sort"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

const candidateStreamedIntentDomain = "enbu.next.local-streamed-member-intent.v1"
const candidateStreamedIntentVersion = 1

type candidateStreamedVersionDigest [sha512.Size384]byte

// New local-only canonical context, deliberately separate from the
// existing buffered member pending and authority issuance schemas.
type candidateStreamedIntentContext struct {
	_                             struct{} `cbor:",toarray"`
	Position                      CandidatePinValue
	Device                        nextwire.DeviceID
	Mode                          CandidateFixturePathMode
	Root, Grant, Anchor, Snapshot candidateLocalCheckpointLocator
	Owners                        []candidateLocalCheckpointOwner
	Selected                      []candidateLocalCheckpointLocator
}
type candidateStreamedIntentBody struct {
	_                         struct{} `cbor:",toarray"`
	Version                   uint64
	Context                   candidateStreamedIntentContext
	Commit                    candidateLocalCheckpointLocator
	Physical                  CandidateOCIManifestID
	Record, Changes, Manifest []byte
	VersionsDigest            candidateStreamedVersionDigest
}

func candidateNewStreamedIntentContext(in *CandidateScaleMemberWriterInput) (*candidateStreamedIntentContext, error) {
	if err := in.checkPosition(); err != nil {
		return nil, err
	}
	if len(in.Selected) > 4096 {
		return nil, nextwire.ErrPayloadBudget
	}
	if err := candidateMemberSelectedRoots(in.Selected); err != nil {
		return nil, err
	}
	w := in.Witness
	out := &candidateStreamedIntentContext{Position: in.Expected, Device: in.Device, Mode: w.mode, Root: candidateLocalLocator(&in.Root), Grant: candidateLocalLocator(&in.Grant), Anchor: candidateLocalLocator(&w.anchor), Snapshot: candidateLocalLocator(&w.snapshot), Owners: make([]candidateLocalCheckpointOwner, len(w.owners)), Selected: make([]candidateLocalCheckpointLocator, 0, len(in.Selected))}
	seen := make([]bool, len(out.Owners))
	for ref := range w.owners {
		loc := w.owners[ref]
		proof := w.verified[ref]
		if !proof.valid() || proof.body.Seq >= uint64(len(out.Owners)) || seen[proof.body.Seq] || !candidateScaleReceiptLocator(&loc, ref, CandidateFixtureAnchorControl) {
			return nil, ErrReference
		}
		seen[proof.body.Seq] = true
		out.Owners[proof.body.Seq] = candidateLocalCheckpointOwner{Sequence: proof.body.Seq, Location: candidateLocalLocator(&loc)}
	}
	selected := slices.Clone(in.Selected)
	sort.Slice(selected, func(i, j int) bool {
		return bytes.Compare(selected[i].Owner.Statement[:], selected[j].Owner.Statement[:]) < 0
	})
	for i := range selected {
		out.Selected = append(out.Selected, candidateLocalLocator(&selected[i]))
	}
	return out, nil
}
func (a *candidateStreamedIntentContext) equal(b *candidateStreamedIntentContext) bool {
	return a != nil && b != nil && a.Position == b.Position && a.Device == b.Device && a.Mode == b.Mode && a.Root == b.Root && a.Grant == b.Grant && a.Anchor == b.Anchor && a.Snapshot == b.Snapshot && a.Owners != nil && b.Owners != nil && a.Selected != nil && b.Selected != nil && slices.Equal(a.Owners, b.Owners) && slices.Equal(a.Selected, b.Selected)
}
func candidateStreamedVersionsDigest(v []nextwire.VersionID) (candidateStreamedVersionDigest, error) {
	if len(v) == 0 || len(v) > 4096 {
		return candidateStreamedVersionDigest{}, nextwire.ErrPayloadBudget
	}
	// Version IDs remain clear only within the current verified operation;
	// signed local body stores just the canonical ordered digest.
	raw, err := artifact.EncodeBounded(v, 4096*80+64)
	if err != nil {
		return candidateStreamedVersionDigest{}, err
	}
	defer clear(raw)
	return candidateStreamedVersionDigest(sha512.Sum384(raw)), nil
}
func candidateNewStreamedIntentBody(p *CandidatePreparedStreamedEdits, expected *candidateStreamedIntentContext) (*candidateStreamedIntentBody, error) {
	if p == nil || p.root == nil || p.root.encoding == nil || !p.original.equal(expected) {
		return nil, ErrReference
	}
	if len(expected.Owners) > CandidateBoundedHistoryLimit+1 {
		return nil, nextwire.ErrPayloadBudget
	}
	dig, err := candidateStreamedVersionsDigest(p.versions)
	if err != nil {
		return nil, err
	}
	out := &candidateStreamedIntentBody{Version: candidateStreamedIntentVersion, Context: *expected, Commit: candidateLocalLocator(&p.root.locator), Physical: p.root.encoding.binding.Manifest, Record: bytes.Clone(p.record), Changes: bytes.Clone(p.changes), Manifest: bytes.Clone(p.root.encoding.wire), VersionsDigest: dig}
	if err = candidateCheckStreamedIntentBody(out); err != nil {
		return nil, err
	}
	return out, nil
}
func candidateCheckStreamedIntentBody(body *candidateStreamedIntentBody) error {
	if body == nil || body.Version != candidateStreamedIntentVersion || !body.Context.Position.valid() || len(body.Context.Owners) == 0 || len(body.Context.Owners) > CandidateBoundedHistoryLimit+1 || uint64(len(body.Context.Owners)) != body.Context.Position.Sequence+1 || body.Context.Selected == nil || len(body.Context.Selected) > 4096 || len(body.Record) == 0 || len(body.Changes) == 0 || len(body.Manifest) == 0 || body.VersionsDigest == (candidateStreamedVersionDigest{}) || body.Physical == (CandidateOCIManifestID{}) {
		return artifact.ErrInvalid
	}
	loc := body.Commit.locator()
	if !candidateScaleReceiptLocator(&loc, loc.Owner, CandidateFixtureCommitRoot) {
		return ErrReference
	}
	for i := range body.Context.Selected {
		selected := body.Context.Selected[i].locator()
		if !candidateScaleReceiptLocator(&selected, selected.Owner, CandidateFixtureCommitRoot) || selected.Owner.Statement == loc.Owner.Statement || i > 0 && bytes.Compare(body.Context.Selected[i-1].Owner.Statement[:], selected.Owner.Statement[:]) >= 0 {
			return ErrReference
		}
	}
	// Exact current context comparison separately checks all owner links,
	// role/position and complete selected set against verified witness.
	return nil
}
func (body *candidateStreamedIntentBody) staged() CandidateStreamedStagedInput {
	return CandidateStreamedStagedInput{Binding: CandidateOCIRootBinding{Locator: body.Commit.locator(), Manifest: body.Physical}, Record: body.Record, Changes: body.Changes, Manifest: body.Manifest}
}
