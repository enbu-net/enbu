package nexttrust

import (
	"context"
	"crypto/rand"
	"crypto/sha512"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

type CandidatePageEditInputForTest struct {
	Initial                        CandidateFixtureInput
	Mode                           CandidateMembershipMode
	Person                         nextwire.PersonID
	Device                         nextwire.DeviceID
	Leaf                           uint64
	ExpectedApproval, NextApproval nextwire.ApprovalID
	Added                          *nextwire.RosterPerson
	ReuseOldPageKeyForTest         bool
}
type CandidatePageEditResultForTest struct {
	RosterChanged, RosterRetained, SeatChanged, SeatRetained, IndexKeyWraps int
	AuthorReads, VerifyReads, Introduced                                    int
}

// Actual signed page-layer fixture; this intentionally does not infer
// complete membership authorization, actual tree generation key
// distribution, retained-root availability or production publication.
func CandidateEditPagesForTest(ctx context.Context, source *CandidateFixtureReader, in *CandidatePageEditInputForTest, signer signing.Signer, b CandidateFixtureBudget) (*CandidatePageEditResultForTest, error) {
	if source == nil || in == nil || signer == nil {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidatePageEditResultForTest, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		t, err := checkCandidateInitialTrust(ctx, reader, &in.Initial, b)
		if err != nil {
			return nil, err
		}
		if t.device != t.grant.body.Authority || !signer.Public().Equal(t.card.Key) {
			return nil, artifact.ErrAuthority
		}
		old, err := candidateOpenScope(ctx, reader, t, in.Initial.Identity, b)
		if err != nil {
			return nil, err
		}
		defer old.close()
		return candidateRunPageEditForTest(ctx, source, reader, old, in, signer, b)
	})
}
func candidateRunPageEditForTest(ctx context.Context, source *CandidateFixtureReader, reader candidateObjectReader, old *candidateAuthenticatedScope, in *CandidatePageEditInputForTest, signer signing.Signer, b CandidateFixtureBudget) (*CandidatePageEditResultForTest, error) {
	prev := old.trust.anchor
	cut := *prev.body
	cut.Seq++
	cut.Previous = &prev.ref
	cut.Horizon = &prev.ref
	cut.Keys.Skips = []nextwire.RecordRef{prev.ref}
	key := old.key
	if in.Mode != CandidateMembershipWriterPromotion {
		cut.Keys.Generation++
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		defer clear(key)
	}
	author := &candidateCountingReader{reader: reader}
	rosterEdit := &candidateRosterPageEdit{mode: in.Mode, person: in.Person, device: in.Device, expectedApproval: in.ExpectedApproval, nextApproval: in.NextApproval, added: in.Added}
	roster, err := candidateAuthorRosterPageEdit(ctx, author, old, rosterEdit, &cut, key, b)
	if err != nil {
		return nil, err
	}
	if in.ReuseOldPageKeyForTest {
		if err = candidateReuseDifferentRosterKeyForTest(ctx, author, old, rosterEdit, &cut, key, roster, b); err != nil {
			return nil, err
		}
	}
	cut.Keys.Roster = roster.index
	introduced := roster.introduced
	var seatEdit *candidateSeatPageEdit
	if in.Mode != CandidateMembershipWriterPromotion {
		seatEdit = &candidateSeatPageEdit{mode: in.Mode, device: in.Device, leaf: in.Leaf}
		seat, err := candidateAuthorSeatPageEdit(ctx, author, old, seatEdit, &cut, b)
		if err != nil {
			return nil, err
		}
		cut.Keys.Seats = seat.index
		introduced = append(introduced, seat.introduced...)
	}
	both, t, err := candidateBuildPageReadbackForTest(source, old, &cut, introduced, signer, b)
	if err != nil {
		return nil, err
	}
	counted := &candidateCountingReader{reader: both}
	// New key is actual author-generated, but no tree-binding claim
	// is made by this layer test. Full membership readback is separate.
	next := &candidateAuthenticatedScope{trust: t, key: key}
	if err = next.loadRosterIndex(ctx, counted, b); err != nil {
		return nil, err
	}
	checked, err := candidateVerifyRosterPageEdit(ctx, counted, old, next, rosterEdit, b)
	if err != nil {
		return nil, err
	}
	result := &CandidatePageEditResultForTest{RosterChanged: checked.changed, RosterRetained: checked.retained, IndexKeyWraps: checked.wraps, AuthorReads: author.reads, Introduced: len(introduced)}
	if seatEdit != nil {
		result.SeatChanged, result.SeatRetained, err = candidateVerifySeatPageEdit(ctx, counted, old, t, seatEdit, b)
		if err != nil {
			return nil, err
		}
	}
	result.VerifyReads = counted.reads
	return result, nil
}
func candidateBuildPageReadbackForTest(source *CandidateFixtureReader, old *candidateAuthenticatedScope, cut *nextwire.Anchor, introduced [][]byte, signer signing.Signer, b CandidateFixtureBudget) (*CandidateFixtureReader, *candidateInitialTrust, error) {
	t := old.trust
	body, _, err := nextwire.EncodeAnchorBody(cut, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, err
	}
	sig, err := nextwire.SignStatement(nextwire.AnchorStatement, body, t.card, signer, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, err
	}
	wire, ref, err := nextwire.EncodeTrustEnvelope(nextwire.AnchorStatement, body, []nextwire.Signature{sig}, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, err
	}
	a, err := CheckAnchor(t.grant, ref, wire, t.cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, err
	}
	prev, ok := source.roots[t.anchorRoot]
	if !ok {
		return nil, nil, ErrFixtureObjectMissing
	}
	previous := make([][]byte, 0, len(prev.objects))
	unique := make(map[nextwire.ObjectID][]byte, len(prev.objects)+len(introduced)+1)
	for id, obj := range prev.objects {
		previous = append(previous, obj.wire)
		unique[id] = obj.wire
	}
	for _, raw := range introduced {
		unique[nextwire.ObjectID(sha512.Sum384(raw))] = raw
	}
	unique[nextwire.ObjectID(sha512.Sum384(wire))] = wire
	current := make([][]byte, 0, len(unique))
	for _, raw := range unique {
		current = append(current, raw)
	}
	both, locs, err := BuildCandidateFixtureReader([]CandidateFixtureBundle{{Role: CandidateFixtureAnchorControl, Owner: t.anchor.ref, Objects: previous}, {Role: CandidateFixtureAnchorControl, Owner: ref, Objects: current}}, CandidateFixtureReaderBudget{MaxRoots: 2, MaxObjects: 16384, MaxBytes: 64 << 20})
	if err != nil {
		return nil, nil, err
	}
	if locs[0] != t.anchorRoot {
		return nil, nil, ErrReference
	}
	return both, candidateTransitionTrust(t, a, &locs[1], t.device), nil
}
