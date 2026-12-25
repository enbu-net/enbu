package nexttrust_test

import (
	"bytes"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type admissionOptions struct {
	writerOnly, reuseRoot, reuseChangedPageKey, badUnchangedPageWrap, changeOtherPage, noApproval, wrongWriterGeneration, changedMaterialDEK, changedMaterialChunk bool
}
type admissionBuilt struct {
	fixture candidateBuilt
	input   nexttrust.CandidateFixtureAdmissionInput
	version nextwire.VersionID
	digest  artifact.Digest
}

func admissionMembers(t *testing.T, opt admissionOptions) (old, next []fixtureMember) {
	t.Helper()
	authority, a := fixtureDeviceSeed(t, 1)
	target, p := fixtureDeviceSeed(t, 2)
	other, o := fixtureDeviceSeed(t, 3)
	admin := fixtureMember{device: authority, pair: a, person: nextwire.PersonID{1}, slot: 0, rights: []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}}
	member := fixtureMember{device: target, pair: p, person: nextwire.PersonID{2}, slot: 1, rights: []nextwire.RosterRight{nextwire.ReadRight}}
	unaffected := fixtureMember{device: other, pair: o, person: nextwire.PersonID{10}, slot: 2, rights: []nextwire.RosterRight{nextwire.ReadRight}}
	old = []fixtureMember{admin, unaffected}
	next = []fixtureMember{admin, member, unaffected}
	if opt.writerOnly {
		old = append([]fixtureMember{admin, member}, unaffected)
		next[1].rights = []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}
	}
	return old, next
}
func admissionPeople(members []fixtureMember, updated bool, opt admissionOptions) [][]nextwire.RosterPerson {
	p := make([][]nextwire.RosterPerson, 2)
	for i := range members {
		m := &members[i]
		approval := nextwire.ApprovalID{1}
		if updated && m.person == (nextwire.PersonID{2}) && !opt.noApproval {
			approval[0] = 2
		}
		person := nextwire.RosterPerson{ID: m.person, Name: "fixture", Rights: m.rights, Leaf: &m.slot, Devices: []nextwire.RosterDevice{{Device: m.device.id, Approval: approval, State: nextwire.ActiveDevice}}}
		page := 0
		if m.person == (nextwire.PersonID{10}) {
			page = 1
		}
		p[page] = append(p[page], person)
	}
	return p
}
func admissionDataKey(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, gen uint64, secret []byte) []byte {
	t.Helper()
	ws := r.Workspace()
	info := append([]byte("enbu.data-key.v1"), ws[:]...)
	info = append(info, scope[:]...)
	return fixtureKey(t, secret, binary.BigEndian.AppendUint64(info, gen))
}

type admissionGeneration struct {
	root    *nexttrust.RootProof
	scope   nextwire.ScopeID
	gen     uint64
	key     []byte
	roster  admissionRosterFixture
	tree    admissionTreeFixture
	seats   [][]byte
	seatsID nextwire.ObjectID
}

func admissionGenerationFixture(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, members []fixtureMember, gen uint64, secret []byte, prior *admissionGeneration, opt admissionOptions) admissionGeneration {
	t.Helper()
	key := admissionDataKey(t, r, scope, gen, secret)
	var oldPages []admissionPage
	var oldLeaves map[uint64]admissionLeaf
	if prior != nil {
		oldPages = prior.roster.pages
		oldLeaves = prior.tree.leaves
	}
	roster := admissionRoster(t, r, scope, gen, key, admissionPeople(members, prior != nil, opt), oldPages, opt)
	var tree admissionTreeFixture
	var seats [][]byte
	var seatsID nextwire.ObjectID
	if prior != nil && opt.writerOnly && !opt.wrongWriterGeneration {
		tree = prior.tree
		seats = prior.seats
		seatsID = prior.seatsID
	} else {
		tree = admissionTree(t, r, scope, members, gen, secret, oldLeaves)
		seats, seatsID = multiSeats(t, r, scope, members)
	}
	return admissionGeneration{root: r, scope: scope, gen: gen, key: key, roster: roster, tree: tree, seats: seats, seatsID: seatsID}
}
func (g *admissionGeneration) keys(root nextwire.RecordRef, skips []nextwire.RecordRef) nextwire.KeysHead {
	return nextwire.KeysHead{Root: root, Recovery: []nextwire.RecoverySeal{}, Roster: g.roster.index, Seats: g.seatsID, Tree: g.tree.tree, Paths: g.tree.paths, Generation: g.gen, Skips: skips}
}
func (g *admissionGeneration) control(anchor []byte, cards ...[]byte) [][]byte {
	objects := append([][]byte{anchor}, cards...)
	objects = append(objects, g.roster.objects...)
	objects = append(objects, g.tree.objects...)
	return append(objects, g.seats...)
}
func admissionAnchorPacks(t *testing.T, g *admissionGeneration, a *nextwire.Anchor, candidates []nextwire.SnapshotCandidate, covered []nextwire.StatementID, marker byte) (snapshot, history, coverage []byte) {
	t.Helper()
	plain, err := nextwire.EncodeSnapshot(candidates, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, a.Snapshot = fixtureSealedPack(t, g.root, g.scope, nextwire.Snapshot, g.key, plain, marker)
	a.SnapshotDigest, err = nextwire.SuppliedSnapshotDigest(candidates, g.scope, g.key, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	history, a.History = fixtureSealedPack(t, g.root, g.scope, nextwire.HistoryIndex, g.key, fixtureEncode(t, []any{[]any{}}), marker+1)
	cp, err := nextwire.EncodeCoverageDelta(&nextwire.CoverageDelta{Covered: covered, Handles: []nextwire.StatementID{}}, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	coverage, a.Coverage = fixtureSealedPack(t, g.root, g.scope, nextwire.Coverage, g.key, cp, marker+2)
	return snapshot, history, coverage
}
func buildAdmissionFixture(t *testing.T, opt admissionOptions) admissionBuilt {
	t.Helper()
	oldMembers, newMembers := admissionMembers(t, opt)
	authority, target := newMembers[0], newMembers[1]
	rootRaw, rootRef := signed(t, nextwire.RootStatement, rootBody(t, nil, 1, rootSigner(authority.device, false)), authority.device)
	r, err := nexttrust.CheckGenesis(rootRef, rootRaw, limit)
	if err != nil {
		t.Fatal(err)
	}
	scope := nextwire.ScopeID{1}
	oldSecret := bytes.Repeat([]byte{5}, 32)
	old := admissionGenerationFixture(t, r, scope, oldMembers, 1, oldSecret, nil, opt)
	membership := old.roster.membership
	grantBody, _, err := nextwire.EncodeGrantBody(&nextwire.Grant{Workspace: r.Workspace(), Scope: scope, Root: rootRef, Term: 1, Authority: authority.device.id, Membership: &membership}, limit)
	if err != nil {
		t.Fatal(err)
	}
	grantRaw, grantRef := signed(t, nextwire.GrantStatement, grantBody, authority.device)
	a := &nextwire.Anchor{Workspace: r.Workspace(), Scope: scope, Grant: grantRef, Keys: old.keys(rootRef, []nextwire.RecordRef{})}
	snap, history, coverage := admissionAnchorPacks(t, &old, a, []nextwire.SnapshotCandidate{}, []nextwire.StatementID{}, 90)
	body, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	anchorRaw, anchorRef := signed(t, nextwire.AnchorStatement, body, authority.device)
	oldCards := [][]byte{}
	for i := 1; i < len(oldMembers); i++ {
		oldCards = append(oldCards, oldMembers[i].device.wire)
	}
	bundles := []nexttrust.CandidateFixtureBundle{
		{Role: nexttrust.CandidateFixtureRootRecord, Owner: rootRef, Objects: [][]byte{rootRaw}},
		{Role: nexttrust.CandidateFixtureGrantRecord, Owner: grantRef, Objects: [][]byte{grantRaw, authority.device.wire}},
		{Role: nexttrust.CandidateFixtureAnchorControl, Owner: anchorRef, Objects: old.control(anchorRaw, oldCards...)},
		{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: anchorRef, Objects: [][]byte{snap, history}},
		{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: anchorRef, Objects: [][]byte{coverage}},
	}
	mode := nexttrust.CandidateFixtureAddReader
	gen := uint64(2)
	secret := bytes.Repeat([]byte{6}, 32)
	if opt.reuseRoot {
		secret = oldSecret
	}
	if opt.writerOnly {
		mode = nexttrust.CandidateFixtureGrantWriter
		gen = 1
		secret = oldSecret
		if opt.wrongWriterGeneration {
			gen = 2
		}
	}
	next := admissionGenerationFixture(t, r, scope, newMembers, gen, secret, &old, opt)
	c := nextwire.Creation{Anchor: anchorRef, Nonce: artifact.ID{1}}
	value, materialPacks := admissionMaterial(t, r, scope)
	commit, commitRef := fixtureWrite(t, r, scope, anchorRef, authority.device, old.key, 93, nextwire.Edit{Artifact: nextwire.CreatedArtifactID(c), Create: &c, Observed: []nextwire.VersionID{}, Value: value})
	commit.Objects = append(commit.Objects, materialPacks...)
	v := nextwire.VersionID{Artifact: nextwire.CreatedArtifactID(c), Commit: commitRef.Statement}
	cut := &nextwire.Anchor{Workspace: r.Workspace(), Scope: scope, Grant: grantRef, Seq: 1, Previous: &anchorRef, Horizon: &anchorRef, Keys: next.keys(rootRef, []nextwire.RecordRef{anchorRef})}
	newValue := value
	if opt.changedMaterialDEK || opt.changedMaterialChunk {
		mutated := *value
		blob := *value.Material.Blob
		blob.DEK = bytes.Clone(blob.DEK)
		blob.Chunks = append([]nextwire.ObjectID{}, blob.Chunks...)
		if opt.changedMaterialDEK {
			blob.DEK[0] ^= 1
		}
		if opt.changedMaterialChunk {
			blob.Chunks[0][0] ^= 1
		}
		mutated.Material.Blob = &blob
		newValue = &mutated
	}
	ns, nh, nc := admissionAnchorPacks(t, &next, cut, []nextwire.SnapshotCandidate{{Version: v, Value: newValue, Author: authority.device.id}}, []nextwire.StatementID{commitRef.Statement}, 100)
	body, _, err = nextwire.EncodeAnchorBody(cut, limit)
	if err != nil {
		t.Fatal(err)
	}
	cutRaw, cutRef := signed(t, nextwire.AnchorStatement, body, authority.device)
	bundles = append(bundles, commit, nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureAnchorControl, Owner: cutRef, Objects: next.control(cutRaw, target.device.wire)}, nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: cutRef, Objects: append([][]byte{ns, nh}, materialPacks...)}, nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: cutRef, Objects: [][]byte{nc}})
	store, loc, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 16, MaxObjects: 64, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	in := nexttrust.CandidateFixtureAdmissionInput{Initial: nexttrust.CandidateFixtureInput{Genesis: rootRef, Root: loc[0], Grant: loc[1], Anchor: loc[2], Snapshot: loc[3], Device: authority.device.id, Identity: authority.pair.Identity}, Commits: loc[5:6], Cut: nexttrust.CandidateFixtureCut{Anchor: loc[6], Snapshot: loc[7], Coverage: loc[8]}, Mode: mode, Participant: target.device.id, ParticipantIdentity: target.pair.Identity}
	return admissionBuilt{fixture: candidateBuilt{reader: store, bundles: bundles, locators: loc}, input: in, version: v, digest: value.Material.Blob.SHA384}
}
func TestCandidateActualReaderAdmissionAndWriterOnly(t *testing.T) {
	t.Parallel()
	for _, writerOnly := range []bool{false, true} {
		f := buildAdmissionFixture(t, admissionOptions{writerOnly: writerOnly})
		reader, r := newFixtureOCIReader(t, &f.fixture, fixtureOCIOptions{})
		out, err := nexttrust.RunCandidateFixtureAdmission(t.Context(), reader, &f.input, candidateBudget)
		if err != nil || out == nil || out.OldGeneration != 1 || out.KeySeparated == writerOnly || out.RootSecretChanged == writerOnly || out.ChangedRosterPages != 1 || out.CheckedPageKeyWraps != 2 || out.PreservedBlobDescriptors != 1 || out.OldBootstrapPages != 2 || out.NewContinuingRolePages != 1 || out.NewParticipantRolePages != 1 || out.ContinuingHPKEOpens != 1 || out.ParticipantHPKEOpens != 1 {
			t.Fatal(out, err)
		}
		m, b, other := r.counts()
		if other != 0 {
			t.Fatal(other)
		}
		t.Logf("writer-only=%v: %d manifest GETs, %d blob GETs, old generation=%d new=%d", writerOnly, m, b, out.OldGeneration, out.NewGeneration)
	}
}
func TestCandidateAdmissionRejectsWrongRotationAndApproval(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		opt  admissionOptions
		want error
	}{
		{"reused root secret", admissionOptions{reuseRoot: true}, nexttrust.ErrCandidateMembershipTransition},
		{"reused changed page key", admissionOptions{reuseChangedPageKey: true}, nexttrust.ErrCandidateMembershipTransition},
		{"wrong unchanged page wrap", admissionOptions{badUnchangedPageWrap: true}, nexttrust.ErrCandidateMembershipTransition},
		{"two changed roster pages", admissionOptions{changeOtherPage: true}, nexttrust.ErrHandoverUnsupported},
		{"writer grant missing approval", admissionOptions{writerOnly: true, noApproval: true}, nexttrust.ErrCandidateMembershipTransition},
		{"writer-only refresh", admissionOptions{writerOnly: true, wrongWriterGeneration: true}, nexttrust.ErrCandidateMembershipTransition}, {"rewritten DEK", admissionOptions{changedMaterialDEK: true}, nexttrust.ErrSnapshotAuditMismatch}, {"rewritten chunk", admissionOptions{changedMaterialChunk: true}, nexttrust.ErrSnapshotAuditMismatch},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := buildAdmissionFixture(t, c.opt)
			out, err := nexttrust.RunCandidateFixtureAdmission(t.Context(), f.fixture.reader, &f.input, candidateBudget)
			if out != nil || !errors.Is(err, c.want) {
				t.Fatal(out, err)
			}
		})
	}
}

func admissionMaterial(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID) (*nextwire.ArtifactValue, [][]byte) {
	t.Helper()
	chunk := bytes.Repeat([]byte{0, 255, 17, 43}, int(nextwire.MaterialChunkBytes)/4)
	tail := []byte{0, 1, 2, 255, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}
	h := sha512.New384()
	_, _ = h.Write(chunk)
	_, _ = h.Write(tail)
	var full artifact.Digest
	copy(full[:], h.Sum(nil))
	dek := bytes.Repeat([]byte{32}, 32)
	a, aid := fixtureMaterialPack(t, r, scope, dek, chunk, 94)
	b, bid := fixtureMaterialPack(t, r, scope, dek, tail, 95)
	value := replayValue("existing binary")
	value.Material = nextwire.ArtifactMaterial{Blob: &nextwire.BlobMaterial{Size: nextwire.MaterialChunkBytes + uint64(len(tail)), SHA384: full, DEK: dek, Chunks: []nextwire.ObjectID{aid, bid}}}
	return value, [][]byte{a, b}
}

func TestCandidateNewReaderReadsRetainedBlobWithoutReencrypt(t *testing.T) {
	t.Parallel()
	f := buildAdmissionFixture(t, admissionOptions{})
	reader, registry := newFixtureOCIReader(t, &f.fixture, fixtureOCIOptions{})
	routine, err := nexttrust.RunCandidateFixtureAdmission(t.Context(), reader, &f.input, candidateBudget)
	if err != nil || routine == nil || routine.PreservedBlobDescriptors != 1 || len(routine.SelectedParticipantMaterial) != 0 {
		t.Fatal(routine, err)
	}
	m, b, other := registry.counts()
	req := materialFull(f.version)
	req.Source = nexttrust.CandidateMaterialSuccessorRoot
	f.input.MaterialReads = []nexttrust.CandidateFixtureMaterialRequest{req}
	out, err := nexttrust.RunCandidateFixtureAdmission(t.Context(), reader, &f.input, materialBudgetForTest())
	if err != nil || out == nil || len(out.SelectedParticipantMaterial) != 1 {
		t.Fatal(out, err)
	}
	material := out.SelectedParticipantMaterial[0]
	if material.Digest != f.digest || material.FetchedChunks != 2 || material.Mode != nexttrust.CandidateMaterialFull {
		t.Fatal(material)
	}
	m2, b2, other2 := registry.counts()
	if m2 != 2*m || b2 != 2*b+2 || other != 0 || other2 != 0 {
		t.Fatal(m, b, m2, b2, other, other2)
	}
}
