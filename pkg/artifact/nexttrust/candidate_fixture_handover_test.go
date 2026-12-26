package nexttrust_test

import (
	"bytes"
	"crypto/hpke"
	"crypto/sha256"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type handoverOptions struct{ staleBase, wrongPrevious, shortThreshold, wrongSigner, missingCarry, missingSnapshotChunk, notReader bool }
type handoverBuilt struct {
	fixture candidateBuilt
	input   nexttrust.CandidateFixtureHandoverInput
	digest  nextwire.Digest
}
type handoverSetup struct {
	root                                  *nexttrust.RootProof
	rootRef, grant, first, cut, nextGrant nextwire.RecordRef
	oldAuth, newAuth, admin               fixtureMember
	members                               []fixtureMember
	old, next                             admissionGeneration
	bundles                               []nexttrust.CandidateFixtureBundle
	firstCoverage, cutCoverage, material  []byte
	value                                 nextwire.SnapshotCandidate
}

func handoverInitial(t *testing.T) *handoverSetup {
	t.Helper()
	_, members := admissionMembers(t, admissionOptions{})
	s := &handoverSetup{oldAuth: members[0], newAuth: members[1], admin: members[2], members: members}
	r0, rootRef := signed(t, nextwire.RootStatement, rootBody(t, nil, 2, rootSigner(s.oldAuth.device, false), rootSigner(s.admin.device, false)), s.oldAuth.device, s.admin.device)
	root, err := nexttrust.CheckGenesis(rootRef, r0, limit)
	if err != nil {
		t.Fatal(err)
	}
	s.root, s.rootRef = root, rootRef
	scope := nextwire.ScopeID{1}
	s.old = admissionGenerationFixture(t, root, scope, members, 1, bytes.Repeat([]byte{5}, 32), nil, admissionOptions{})
	membership := s.old.roster.membership
	gb, _, err := nextwire.EncodeGrantBody(&nextwire.Grant{Workspace: root.Workspace(), Scope: scope, Root: rootRef, Term: 1, Authority: s.oldAuth.device.id, Membership: &membership}, limit)
	if err != nil {
		t.Fatal(err)
	}
	grantRaw, grant := signed(t, nextwire.GrantStatement, gb, s.oldAuth.device, s.admin.device)
	s.grant = grant
	a := &nextwire.Anchor{Workspace: root.Workspace(), Scope: scope, Grant: grant, Keys: s.old.keys(rootRef, []nextwire.RecordRef{})}
	snap, history, cov := admissionAnchorPacks(t, &s.old, a, []nextwire.SnapshotCandidate{}, []nextwire.StatementID{}, 90)
	ab, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	raw, first := signed(t, nextwire.AnchorStatement, ab, s.oldAuth.device)
	s.first, s.firstCoverage = first, cov
	s.bundles = []nexttrust.CandidateFixtureBundle{
		{Role: nexttrust.CandidateFixtureRootRecord, Owner: rootRef, Objects: [][]byte{r0}},
		{Role: nexttrust.CandidateFixtureGrantRecord, Owner: grant, Objects: [][]byte{grantRaw, s.oldAuth.device.wire}},
		{Role: nexttrust.CandidateFixtureAnchorControl, Owner: first, Objects: s.old.control(raw, s.newAuth.device.wire, s.admin.device.wire)},
		{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: first, Objects: [][]byte{snap, history}},
		{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: first, Objects: [][]byte{cov}},
	}
	return s
}
func (s *handoverSetup) oldCut(t *testing.T) {
	t.Helper()
	dek := bytes.Repeat([]byte{45}, 32)
	pack, id := fixtureMaterialPack(t, s.root, s.old.scope, dek, removalBinary, 80)
	s.material = pack
	value := replayValue("handover material")
	value.Material = nextwire.ArtifactMaterial{Blob: &nextwire.BlobMaterial{Size: uint64(len(removalBinary)), SHA256: nextwire.Digest(sha256.Sum256(removalBinary)), DEK: dek, Chunks: []nextwire.ObjectID{id}}}
	creation := nextwire.Creation{Anchor: s.first, Nonce: artifact.ID{1}}
	edit := nextwire.Edit{Artifact: nextwire.CreatedArtifactID(creation), Create: &creation, Observed: []nextwire.VersionID{}, Value: value}
	commit, ref := fixtureWrite(t, s.root, s.old.scope, s.first, s.oldAuth.device, s.old.key, 81, edit)
	commit.Objects = append(commit.Objects, pack)
	s.bundles = append(s.bundles, commit)
	s.value = nextwire.SnapshotCandidate{Version: nextwire.VersionID{Artifact: edit.Artifact, Commit: ref.Statement}, Value: value, Author: s.oldAuth.device.id}
	cut := &nextwire.Anchor{Workspace: s.root.Workspace(), Scope: s.old.scope, Grant: s.grant, Seq: 1, Previous: &s.first, Horizon: &s.first, Keys: s.old.keys(s.rootRef, []nextwire.RecordRef{s.first})}
	snap, history, cov := admissionAnchorPacks(t, &s.old, cut, []nextwire.SnapshotCandidate{s.value}, []nextwire.StatementID{ref.Statement}, 100)
	body, _, err := nextwire.EncodeAnchorBody(cut, limit)
	if err != nil {
		t.Fatal(err)
	}
	raw, cutRef := signed(t, nextwire.AnchorStatement, body, s.oldAuth.device)
	s.cut, s.cutCoverage = cutRef, cov
	s.bundles = append(s.bundles,
		nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureAnchorControl, Owner: cutRef, Objects: s.old.control(raw, s.newAuth.device.wire, s.admin.device.wire)},
		nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: cutRef, Objects: [][]byte{snap, history, pack}},
		nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: cutRef, Objects: [][]byte{cov}})
}
func (s *handoverSetup) newGeneration(t *testing.T) {
	t.Helper()
	root, scope := s.root, s.old.scope
	secret := bytes.Repeat([]byte{6}, 32)
	key := admissionDataKey(t, root, scope, 2, secret)
	roster := admissionRoster(t, root, scope, 2, key, admissionPeople(s.members, false, admissionOptions{}), s.old.roster.pages, admissionOptions{})
	ordered := []fixtureMember{s.newAuth, s.oldAuth, s.admin}
	leaves := make(map[uint64]admissionLeaf, len(ordered))
	for i := range ordered {
		m := &ordered[i]
		seed := fixtureTreeSecret(2, m.slot)
		priv, err := hpke.MLKEM768X25519().DeriveKeyPair(seed[:])
		if err != nil {
			t.Fatal(err)
		}
		wrap, err := age.EncryptForPublicKeys(seed[:], []string{m.device.card.Recipient})
		if err != nil {
			t.Fatal(err)
		}
		raw, id := fixturePack(t, root, scope, nextwire.TreeLeaf, fixtureEncode(t, []any{m.slot, m.person, priv.PublicKey().Bytes(), []any{[]any{m.device.id, wrap}}, s.newAuth.device.id}))
		leaves[m.slot] = admissionLeaf{object: raw, id: id, public: priv.PublicKey()}
	}
	tree := admissionTree(t, root, scope, ordered, 2, secret, leaves)
	seats, seatsID := multiSeats(t, root, scope, s.members)
	s.next = admissionGeneration{root: root, scope: scope, gen: 2, key: key, roster: roster, tree: tree, seats: seats, seatsID: seatsID}
}
func (s *handoverSetup) newTerm(t *testing.T, opt handoverOptions) {
	t.Helper()
	base := s.cut
	if opt.staleBase {
		base = s.first
	}
	gb, _, err := nextwire.EncodeGrantBody(&nextwire.Grant{Workspace: s.root.Workspace(), Scope: s.old.scope, Root: s.rootRef, Previous: &s.grant, Term: 2, Authority: s.newAuth.device.id, Base: &base}, limit)
	if err != nil {
		t.Fatal(err)
	}
	signers := []testDevice{s.oldAuth.device, s.admin.device}
	if opt.shortThreshold {
		signers = signers[:1]
	}
	grantRaw, g := signed(t, nextwire.GrantStatement, gb, signers...)
	s.nextGrant = g
	s.bundles = append(s.bundles, nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureGrantRecord, Owner: g, Objects: [][]byte{grantRaw, s.newAuth.device.wire}})
	s.newGeneration(t)
	prev := s.cut
	if opt.wrongPrevious {
		prev = s.first
	}
	a := &nextwire.Anchor{Workspace: s.root.Workspace(), Scope: s.next.scope, Grant: g, Previous: &prev, Horizon: &s.first, Keys: s.next.keys(s.rootRef, []nextwire.RecordRef{})}
	snap, history, cov := admissionAnchorPacks(t, &s.next, a, []nextwire.SnapshotCandidate{s.value}, []nextwire.StatementID{}, 110)
	body, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	signer := s.newAuth.device
	if opt.wrongSigner {
		signer = s.oldAuth.device
	}
	raw, ref := signed(t, nextwire.AnchorStatement, body, signer)
	snapshotObjects := [][]byte{snap, history, s.material}
	if opt.missingSnapshotChunk {
		snapshotObjects = snapshotObjects[:2]
	}
	carry := [][]byte{s.firstCoverage, s.cutCoverage}
	if opt.missingCarry {
		carry = carry[:1]
	}
	s.bundles = append(s.bundles,
		nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureAnchorControl, Owner: ref, Objects: s.next.control(raw, s.oldAuth.device.wire, s.admin.device.wire)},
		nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: ref, Objects: snapshotObjects},
		nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: ref, Objects: [][]byte{cov}},
		nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureCoverageCarry, Owner: ref, Objects: carry})
}
func buildHandoverFixture(t *testing.T, opt handoverOptions) handoverBuilt {
	t.Helper()
	s := handoverInitial(t)
	if opt.notReader {
		d, p := fixtureDeviceSeed(t, 9)
		s.newAuth = fixtureMember{device: d, pair: p, person: nextwire.PersonID{9}, slot: 3, rights: []nextwire.RosterRight{nextwire.ReadRight}}
		s.bundles[2].Objects = append(s.bundles[2].Objects, d.wire)
	}
	s.oldCut(t)
	s.newTerm(t, opt)
	store, loc, err := nexttrust.BuildCandidateFixtureReader(s.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: len(s.bundles), MaxObjects: 256, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	in := nexttrust.CandidateFixtureHandoverInput{Initial: nexttrust.CandidateFixtureInput{Genesis: s.rootRef, Root: loc[0], Grant: loc[1], Anchor: loc[2], Snapshot: loc[3], Device: s.oldAuth.device.id, Identity: s.oldAuth.pair.Identity}, InitialCoverage: loc[4], OldCommit: loc[5], OldCut: nexttrust.CandidateFixtureCut{Anchor: loc[6], Snapshot: loc[7], Coverage: loc[8]}, NewAuthority: s.newAuth.device.id, NewIdentity: s.newAuth.pair.Identity, Grant: loc[9], First: nexttrust.CandidateFixtureCut{Anchor: loc[10], Snapshot: loc[11], Coverage: loc[12]}, CoverageCarry: loc[13]}
	return handoverBuilt{fixture: candidateBuilt{reader: store, bundles: s.bundles, locators: loc}, input: in, digest: s.value.Value.Material.Blob.SHA256}
}
func TestCandidateActualNormalHandover(t *testing.T) {
	t.Parallel()
	f := buildHandoverFixture(t, handoverOptions{})
	reader, r := newFixtureOCIReader(t, &f.fixture, fixtureOCIOptions{})
	out, err := nexttrust.RunCandidateFixtureHandover(t.Context(), reader, &f.input, removalBudget())
	if err != nil || out == nil || out.OldTerm != 1 || out.NewTerm != 2 || out.OldGeneration != 1 || out.NewGeneration != 2 || out.CoveragePacksCarried != 2 || !out.NewAuthorityWasReader || !out.OldGrantSuperseded || out.OldMaterial.Digest != f.digest || out.NewMaterial.Digest != f.digest {
		t.Fatal(out, err)
	}
	m, b, other := r.counts()
	if other != 0 {
		t.Fatal(other)
	}
	t.Logf("trusted authority transfer own Snapshot+carry verified: %d manifest GETs, %d blob GETs", m, b)
}
func TestCandidateHandoverRejectsInvalidTrustAndOwnership(t *testing.T) {
	t.Parallel()
	for _, opt := range []handoverOptions{{staleBase: true}, {wrongPrevious: true}, {shortThreshold: true}, {wrongSigner: true}, {missingCarry: true}, {missingSnapshotChunk: true}, {notReader: true}} {
		f := buildHandoverFixture(t, opt)
		out, err := nexttrust.RunCandidateFixtureHandover(t.Context(), f.fixture.reader, &f.input, removalBudget())
		if err == nil || out != nil {
			t.Fatal("invalid handover accepted", opt)
		}
		if opt.notReader && !errors.Is(err, artifact.ErrAuthority) {
			t.Fatal("valid nonreader card did not fail actual base access", err)
		}
		if opt.wrongPrevious && !errors.Is(err, nexttrust.ErrReference) {
			t.Fatal("wrong previous link did not fail", err)
		}
		if opt.shortThreshold && !errors.Is(err, nexttrust.ErrThreshold) {
			t.Fatal("wrong threshold error", err)
		}
		if opt.staleBase && !errors.Is(err, nexttrust.ErrHandoverUnsupported) {
			t.Fatal("stale base did not need review", err)
		}
		if (opt.missingCarry || opt.missingSnapshotChunk) && !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
			t.Fatal("missing own root object not detected", err)
		}
	}
	f := buildHandoverFixture(t, handoverOptions{})
	f.input.First.Snapshot = f.input.OldCut.Snapshot
	if out, err := nexttrust.RunCandidateFixtureHandover(t.Context(), f.fixture.reader, &f.input, removalBudget()); out != nil || !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal("old term Snapshot substituted", out, err)
	}
}
