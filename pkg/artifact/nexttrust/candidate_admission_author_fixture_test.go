package nexttrust

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"math/big"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

// CandidateAdmissionRandomFenceForTest draws a fresh cryptographic
// random Person ID constrained to either side of the actual verified
// owner's random ID, solely to cover both positions deterministically
// in tests. The public author uses unrestricted random IDs.
func CandidateAdmissionRandomFenceForTest(ctx context.Context, source *CandidateFixtureReader, in *CandidateReaderAdmissionInput, signer signing.Signer, b CandidateFirstCutBudget, before bool) (*CandidateReaderAdmissionPlan, error) {
	return secretmem.Run(func() (*CandidateReaderAdmissionPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		ready, err := candidateOpenAdmissionAuthor(ctx, reader, in, b.Fixture)
		if err != nil {
			return nil, err
		}
		defer ready.base.scope.close()
		owner := new(big.Int).SetBytes(ready.people[0].ID[:])
		var lower, bound *big.Int
		if before {
			lower = big.NewInt(0)
			bound = new(big.Int).Set(owner)
		} else {
			lower = new(big.Int).Add(owner, big.NewInt(1))
			bound = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), lower)
		}
		if bound.Sign() <= 0 {
			return nil, artifact.ErrInvalid
		}
		draw, err := rand.Int(rand.Reader, bound)
		if err != nil {
			return nil, err
		}
		id := new(big.Int).Add(lower, draw)
		var person nextwire.PersonID
		id.FillBytes(person[:])
		member, err := candidateMakeReaderPerson(person, in.Approval.Name, ready.join.Device)
		if err != nil {
			return nil, err
		}
		return candidateAuthorReaderAdmission(ctx, reader, ready, member, &in.First.Commit, signer, b)
	})
}
func TestCandidateAdmissionChangedFenceNegativeBoundaries(t *testing.T) {
	t.Parallel()
	var a, b nextwire.PersonID
	if _, err := rand.Read(a[:]); err != nil {
		t.Fatal(err)
	}
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("random collision")
	}
	// Regardless of relative ordering, a changed page cannot claim an
	// arbitrary fence which disagrees with its exact sorted first ID.
	refs := []nextwire.RosterRef{{First: a, Page: nextwire.ObjectID{1}}}
	if err := candidateRosterFences(refs, 0, []nextwire.RosterPerson{{ID: b}}); !errors.Is(err, ErrReference) {
		t.Fatal(err)
	}
	old := &candidateAuthenticatedScope{roster: refs}
	next := &candidateAuthenticatedScope{roster: []nextwire.RosterRef{{First: b, Page: nextwire.ObjectID{1}}}}
	if _, err := candidateChangedPage(old, next); !errors.Is(err, ErrCandidateMembershipTransition) {
		t.Fatal(err)
	}
	next.roster[0].Page = nextwire.ObjectID{2}
	if at, err := candidateChangedPage(old, next); err != nil || at != 0 {
		t.Fatal(at, err)
	}
	// If a later page fence moved below an actual unchanged neighbor's
	// last ID, the new index boundary must reject that neighbor.
	var c nextwire.PersonID
	if _, err := rand.Read(c[:]); err != nil {
		t.Fatal(err)
	}
	ids := []nextwire.PersonID{a, b, c}
	slices.SortFunc(ids, func(a, b nextwire.PersonID) int { return bytes.Compare(a[:], b[:]) })
	if ids[0] == ids[1] || ids[1] == ids[2] {
		t.Fatal("random collision")
	}
	refs = []nextwire.RosterRef{{First: ids[0], Page: nextwire.ObjectID{1}}, {First: ids[1], Page: nextwire.ObjectID{2}}}
	// This is a structurally ordered index, but its changed next fence
	// overlaps the preceding actual page's last person.
	if err := candidateRosterFences(refs, 0, []nextwire.RosterPerson{{ID: ids[0]}, {ID: ids[2]}}); !errors.Is(err, ErrReference) {
		t.Fatal(err)
	}
}

// CandidateWrongAdmissionFenceForTest makes an actual authority-signed
// synthetic negative control: the new roster index's first fence does
// not match the exact first person of its authenticated page.
func CandidateWrongAdmissionFenceForTest(ctx context.Context, source *CandidateFixtureReader, in *CandidateAuthoredAdmissionInput, valid *CandidateReaderAdmissionPlan, signer signing.Signer, b CandidateFixtureBudget) (*CandidateReaderAdmissionPlan, error) {
	return secretmem.Run(func() (*CandidateReaderAdmissionPlan, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return nil, err
		}
		ready, err := candidateOpenAdmissionAuthor(ctx, reader, &in.Request, b)
		if err != nil {
			return nil, err
		}
		defer ready.base.scope.close()
		old := ready.base.scope
		proof, err := candidateReadExactSuccessor(ctx, reader, old, &valid.Cut.Anchor, b)
		if err != nil {
			return nil, err
		}
		trust := candidateTransitionTrust(old.trust, proof, &valid.Cut.Anchor, old.trust.device)
		s, err := candidateOpenTransitionScope(ctx, reader, trust, in.Request.First.Initial.Identity, b)
		if err != nil {
			return nil, err
		}
		defer s.close()
		cut := *proof.body
		oldIndex := cut.Keys.Roster
		refs := append([]nextwire.RosterRef{}, s.roster...)
		refs[0].First[0] ^= 0x80
		plain, err := nextwire.EncodeRosterIndex(refs, b.Payload.MaxBytes)
		if err != nil {
			return nil, err
		}
		defer clear(plain)
		index, id, err := nextcandidate.SealPack(cut.Workspace, cut.Scope, nextwire.RosterIndex, s.key, plain, b.Payload.MaxBytes, b.MaxPackBytes)
		if err != nil {
			return nil, err
		}
		cut.Keys.Roster = id
		return candidateResignFenceForTest(&cut, oldIndex, index, ready, valid, signer, b)
	})
}
func candidateResignFenceForTest(cut *nextwire.Anchor, oldIndex nextwire.ObjectID, index []byte, ready *candidateAdmissionAuthorBase, valid *CandidateReaderAdmissionPlan, signer signing.Signer, b CandidateFixtureBudget) (*CandidateReaderAdmissionPlan, error) {
	t := ready.base.scope.trust
	body, _, err := nextwire.EncodeAnchorBody(cut, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	sig, err := nextwire.SignStatement(nextwire.AnchorStatement, body, t.card, signer, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	wire, ref, err := nextwire.EncodeTrustEnvelope(nextwire.AnchorStatement, body, []nextwire.Signature{sig}, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	bundles := append([]CandidateFixtureBundle{}, valid.Bundles...)
	control := append([][]byte{}, bundles[0].Objects...)
	control[0] = wire
	found := false
	for i, raw := range control {
		if nextwire.ObjectID(sha256.Sum256(raw)) == oldIndex {
			control[i] = index
			found = true
			break
		}
	}
	if !found {
		return nil, ErrReference
	}
	bundles[0].Objects = control
	for i := range bundles {
		bundles[i].Owner = ref
	}
	_, locs, err := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 3, MaxObjects: 64, MaxBytes: 32 << 20})
	if err != nil {
		return nil, err
	}
	return &CandidateReaderAdmissionPlan{Cut: CandidateFixtureCut{Anchor: locs[0], Snapshot: locs[1], Coverage: locs[2]}, Bundles: bundles, Join: valid.Join, Participant: valid.Participant, Generation: valid.Generation}, nil
}

// CandidateReaderCommitAuthorizationForTest is a defensive role test:
// an actually valid participant signature does not grant write rights.
// It uses a synthetic record only and does not create a real edit.
func CandidateReaderCommitAuthorizationForTest(ctx context.Context, source *CandidateFixtureOCIReader, in *CandidateAuthoredAdmissionInput, signer signing.Signer, b CandidateFixtureBudget) error {
	_, err := secretmem.Run(func() (struct{}, error) {
		reader, err := source.candidateOperation()
		if err != nil {
			return struct{}{}, err
		}
		ready, err := candidateOpenAdmissionAuthor(ctx, reader, &in.Request, b)
		if err != nil {
			return struct{}{}, err
		}
		defer ready.base.scope.close()
		base := ready.base
		req := &CandidateFixtureAdmissionInput{Initial: in.Request.First.Initial, Commits: []CandidateFixtureLocator{in.Request.First.Commit}, Cut: in.Cut, Mode: CandidateFixtureAddReader, Participant: ready.join.Device, ParticipantIdentity: in.ParticipantIdentity}
		got, err := candidateAdmissionStep(ctx, reader, base.scope, base.snapshot, base.core, req, nil, b)
		if err != nil {
			return struct{}{}, err
		}
		defer got.scope.close()
		return struct{}{}, candidateTryReaderSignedCommit(ctx, reader, got.scope, ready.join, signer, b)
	})
	return err
}
func candidateTryReaderSignedCommit(ctx context.Context, reader candidateObjectReader, s *candidateAuthenticatedScope, join *nextwire.UnverifiedJoinRequest, signer signing.Signer, b CandidateFixtureBudget) error {
	a := s.trust.anchor
	body, _, err := nextwire.EncodeCommitBody(a.body.Workspace, a.body.Scope, a.ref, join.Device, nextwire.ObjectID{1}, b.MaxRecordBytes)
	if err != nil {
		return err
	}
	sig, err := nextwire.SignStatement(nextwire.CommitStatement, body, &join.Request.Card, signer, b.MaxRecordBytes)
	if err != nil {
		return err
	}
	if err := nextwire.VerifyStatementSignature(nextwire.CommitStatement, body, sig, &join.Request.Card, b.MaxRecordBytes); err != nil {
		return err
	}
	wire, ref, err := nextwire.EncodeCommitEnvelope(body, sig, b.MaxRecordBytes)
	if err != nil {
		return err
	}
	bundle := CandidateFixtureBundle{Role: CandidateFixtureCommitRoot, Owner: ref, Objects: [][]byte{wire}}
	pending, locs, err := BuildCandidateFixtureReader([]CandidateFixtureBundle{bundle}, CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: 1, MaxBytes: 4 << 20})
	if err != nil {
		return err
	}
	overlay := &issuanceAuditReader{base: reader, pending: pending, seen: make(map[CandidateFixtureLocator]map[nextwire.ObjectID]bool)}
	_, err = candidateCommit(ctx, overlay, s, &locs[0], b)
	return err
}
