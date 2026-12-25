package nexttrust_test

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"sort"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type removalOptions struct {
	keepRemoved, reuseRoot, reuseDEK, reuseChunk, wrongPlaintext, leakedRemovedLeaf bool
}
type removalBuilt struct {
	fixture candidateBuilt
	input   nexttrust.CandidateFixtureRemovalInput
	digest  nextwire.Digest
}
type removalSetup struct {
	root               *nexttrust.RootProof
	rootRef, grantRef  nextwire.RecordRef
	admin, removed     fixtureMember
	old, new           admissionGeneration
	anchor, nextAnchor nextwire.RecordRef
	material           []byte
	value              nextwire.SnapshotCandidate
	bundles            []nexttrust.CandidateFixtureBundle
}

func removalInitial(t *testing.T, opt removalOptions) *removalSetup {
	t.Helper()
	remaining, oldMembers := admissionMembers(t, admissionOptions{})
	s := &removalSetup{admin: oldMembers[0], removed: oldMembers[1]}
	rootRaw, rootRef := signed(t, nextwire.RootStatement, rootBody(t, nil, 1, rootSigner(s.admin.device, false)), s.admin.device)
	r, err := nexttrust.CheckGenesis(rootRef, rootRaw, limit)
	if err != nil {
		t.Fatal(err)
	}
	s.root, s.rootRef = r, rootRef
	scope := nextwire.ScopeID{1}
	oldSecret := bytes.Repeat([]byte{5}, 32)
	s.old = admissionGenerationFixture(t, r, scope, oldMembers, 1, oldSecret, nil, admissionOptions{})
	membership := s.old.roster.membership
	gb, _, err := nextwire.EncodeGrantBody(&nextwire.Grant{Workspace: r.Workspace(), Scope: scope, Root: rootRef, Term: 1, Authority: s.admin.device.id, Membership: &membership}, limit)
	if err != nil {
		t.Fatal(err)
	}
	grantRaw, grantRef := signed(t, nextwire.GrantStatement, gb, s.admin.device)
	s.grantRef = grantRef
	anchor := &nextwire.Anchor{Workspace: r.Workspace(), Scope: scope, Grant: grantRef, Keys: s.old.keys(rootRef, []nextwire.RecordRef{})}
	snap, history, cov := admissionAnchorPacks(t, &s.old, anchor, []nextwire.SnapshotCandidate{}, []nextwire.StatementID{}, 90)
	ab, _, err := nextwire.EncodeAnchorBody(anchor, limit)
	if err != nil {
		t.Fatal(err)
	}
	anchorRaw, anchorRef := signed(t, nextwire.AnchorStatement, ab, s.admin.device)
	s.anchor = anchorRef
	s.bundles = []nexttrust.CandidateFixtureBundle{
		{Role: nexttrust.CandidateFixtureRootRecord, Owner: rootRef, Objects: [][]byte{rootRaw}},
		{Role: nexttrust.CandidateFixtureGrantRecord, Owner: grantRef, Objects: [][]byte{grantRaw, s.admin.device.wire}},
		{Role: nexttrust.CandidateFixtureAnchorControl, Owner: anchorRef, Objects: s.old.control(anchorRaw, oldMembers[1].device.wire, oldMembers[2].device.wire)},
		{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: anchorRef, Objects: [][]byte{snap, history}},
		{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: anchorRef, Objects: [][]byte{cov}},
	}
	newSecret := bytes.Repeat([]byte{6}, 32)
	if opt.reuseRoot {
		newSecret = oldSecret
	}
	if opt.keepRemoved {
		remaining = oldMembers
	}
	s.new = admissionGenerationFixture(t, r, scope, remaining, 2, newSecret, &s.old, admissionOptions{})
	if opt.leakedRemovedLeaf {
		s.new.tree = admissionTree(t, r, scope, oldMembers, 2, newSecret, s.old.tree.leaves)
	}
	return s
}

var removalBinary = []byte{0, 255, 2, 0, 17, 5, 99, 12, 0, 2, 4, 1, 127, 0, 0, 3, 4}

func (s *removalSetup) remove(t *testing.T) {
	t.Helper()
	dek := bytes.Repeat([]byte{33}, 32)
	pack, id := fixtureMaterialPack(t, s.root, s.old.scope, dek, removalBinary, 80)
	s.material = pack
	value := replayValue("previous")
	value.Material = nextwire.ArtifactMaterial{Blob: &nextwire.BlobMaterial{Size: uint64(len(removalBinary)), SHA256: nextwire.Digest(sha256.Sum256(removalBinary)), DEK: dek, Chunks: []nextwire.ObjectID{id}}}
	creation := nextwire.Creation{Anchor: s.anchor, Nonce: artifact.ID{1}}
	edit := nextwire.Edit{Artifact: nextwire.CreatedArtifactID(creation), Create: &creation, Observed: []nextwire.VersionID{}, Value: value}
	commit, ref := fixtureWrite(t, s.root, s.old.scope, s.anchor, s.admin.device, s.old.key, 81, edit)
	commit.Objects = append(commit.Objects, pack)
	s.bundles = append(s.bundles, commit)
	s.value = nextwire.SnapshotCandidate{Version: nextwire.VersionID{Artifact: edit.Artifact, Commit: ref.Statement}, Value: value, Author: s.admin.device.id}
	cut := &nextwire.Anchor{Workspace: s.root.Workspace(), Scope: s.new.scope, Grant: s.grantRef, Seq: 1, Previous: &s.anchor, Horizon: &s.anchor, Keys: s.new.keys(s.rootRef, []nextwire.RecordRef{s.anchor})}
	snap, history, cov := admissionAnchorPacks(t, &s.new, cut, []nextwire.SnapshotCandidate{s.value}, []nextwire.StatementID{ref.Statement}, 100)
	body, _, err := nextwire.EncodeAnchorBody(cut, limit)
	if err != nil {
		t.Fatal(err)
	}
	raw, cutRef := signed(t, nextwire.AnchorStatement, body, s.admin.device)
	s.nextAnchor = cutRef
	s.bundles = append(s.bundles,
		nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureAnchorControl, Owner: cutRef, Objects: s.new.control(raw)},
		nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: cutRef, Objects: [][]byte{snap, history, s.material}},
		nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: cutRef, Objects: [][]byte{cov}})
}
func (s *removalSetup) rekey(t *testing.T, opt removalOptions) {
	t.Helper()
	creation := nextwire.Creation{Anchor: s.nextAnchor, Nonce: artifact.ID{2}}
	fresh := replayValue("new post-removal content")
	edit := nextwire.Edit{Artifact: nextwire.CreatedArtifactID(creation), Create: &creation, Observed: []nextwire.VersionID{}, Value: fresh}
	commit, ref := fixtureWrite(t, s.root, s.new.scope, s.nextAnchor, s.admin.device, s.new.key, 110, edit)
	s.bundles = append(s.bundles, commit)
	newValue := nextwire.SnapshotCandidate{Version: nextwire.VersionID{Artifact: edit.Artifact, Commit: ref.Statement}, Value: fresh, Author: s.admin.device.id}
	plain := bytes.Clone(removalBinary)
	if opt.wrongPlaintext {
		plain[0] ^= 1
	}
	dek := bytes.Repeat([]byte{34}, 32)
	if opt.reuseDEK {
		dek = s.value.Value.Material.Blob.DEK
	}
	pack, id := fixtureMaterialPack(t, s.root, s.new.scope, dek, plain, 112)
	if opt.reuseChunk {
		pack = s.material
		id = s.value.Value.Material.Blob.Chunks[0]
	}
	rekeyed := s.value
	value := *s.value.Value
	old := s.value.Value.Material.Blob
	value.Material.Blob = &nextwire.BlobMaterial{Size: old.Size, SHA256: old.SHA256, DEK: dek, Chunks: []nextwire.ObjectID{id}}
	rekeyed.Value = &value
	live := []nextwire.SnapshotCandidate{rekeyed, newValue}
	sort.Slice(live, func(i, j int) bool {
		return bytes.Compare(live[i].Version.Artifact[:], live[j].Version.Artifact[:]) < 0
	})
	a := &nextwire.Anchor{Workspace: s.root.Workspace(), Scope: s.new.scope, Grant: s.grantRef, Seq: 2, Previous: &s.nextAnchor, Horizon: &s.nextAnchor, Keys: s.new.keys(s.rootRef, []nextwire.RecordRef{s.nextAnchor, s.anchor})}
	snap, history, cov := admissionAnchorPacks(t, &s.new, a, live, []nextwire.StatementID{ref.Statement}, 120)
	body, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	raw, cut := signed(t, nextwire.AnchorStatement, body, s.admin.device)
	s.bundles = append(s.bundles,
		nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureAnchorControl, Owner: cut, Objects: s.new.control(raw)},
		nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: cut, Objects: [][]byte{snap, history, pack}},
		nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: cut, Objects: [][]byte{cov}})
}
func buildRemovalFixture(t *testing.T, opt removalOptions) removalBuilt {
	t.Helper()
	s := removalInitial(t, opt)
	s.remove(t)
	s.rekey(t, opt)
	store, loc, err := nexttrust.BuildCandidateFixtureReader(s.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: len(s.bundles), MaxObjects: 256, MaxBytes: 16 << 20})
	if err != nil {
		t.Fatal(err)
	}
	in := nexttrust.CandidateFixtureRemovalInput{Initial: nexttrust.CandidateFixtureInput{Genesis: s.rootRef, Root: loc[0], Grant: loc[1], Anchor: loc[2], Snapshot: loc[3], Device: s.admin.device.id, Identity: s.admin.pair.Identity}, Removed: s.removed.device.id, RemovedIdentity: s.removed.pair.Identity, OldCommit: loc[5], Removal: nexttrust.CandidateFixtureCut{Anchor: loc[6], Snapshot: loc[7], Coverage: loc[8]}, NewCommit: loc[9], Rekey: nexttrust.CandidateFixtureCut{Anchor: loc[10], Snapshot: loc[11], Coverage: loc[12]}}
	return removalBuilt{fixture: candidateBuilt{reader: store, bundles: s.bundles, locators: loc}, input: in, digest: s.value.Value.Material.Blob.SHA256}
}
func removalBudget() nexttrust.CandidateFixtureBudget {
	b := candidateBudget
	b.Material = nexttrust.CandidateFixtureMaterialBudget{MaxRequests: 3, MaxChunks: 4, MaxFetchedBytes: 4 * uint64(len(removalBinary)), MaxPackBytes: limit}
	return b
}
func TestCandidateActualReaderRemovalAndRekey(t *testing.T) {
	t.Parallel()
	f := buildRemovalFixture(t, removalOptions{})
	reader, r := newFixtureOCIReader(t, &f.fixture, fixtureOCIOptions{})
	out, err := nexttrust.RunCandidateFixtureRemoval(t.Context(), reader, &f.input, removalBudget())
	if err != nil || out == nil || out.OldGeneration != 1 || out.NewGeneration != 2 || !out.RemovedSeatDenied || !out.RemovedRosterDenied || !out.RemovedLeafDenied || !out.OldSnapshotKeyDenied || !out.OldChangesKeyDenied || !out.OldMaterialKeyDenied || out.OldMaterial.Digest != f.digest || out.RetainedMaterial.Digest != f.digest || out.RekeyedMaterial.Digest != f.digest {
		t.Fatal(out, err)
	}
	m, b, other := r.counts()
	if other != 0 {
		t.Fatal(other)
	}
	t.Logf("actual removed old reader retained material, continuing rekey verified: %d manifest GETs, %d blob GETs", m, b)
}
func TestCandidateRemovalRejectsInvalidMembershipAndRekey(t *testing.T) {
	t.Parallel()
	for _, opt := range []removalOptions{{keepRemoved: true}, {reuseRoot: true}, {reuseDEK: true}, {reuseChunk: true}, {wrongPlaintext: true}, {leakedRemovedLeaf: true}} {
		f := buildRemovalFixture(t, opt)
		out, err := nexttrust.RunCandidateFixtureRemoval(t.Context(), f.fixture.reader, &f.input, removalBudget())
		want := nexttrust.ErrCandidateMembershipTransition
		if opt.wrongPlaintext {
			want = nexttrust.ErrCandidateMaterialDigest
		}
		if opt.leakedRemovedLeaf {
			want = nexttrust.ErrCandidateRemovedLeafRetained
		}
		if !errors.Is(err, want) || out != nil {
			t.Fatal("invalid removal/rekey result", opt, out, err, want)
		}
	}
}
func TestCandidateRemovalCumulativeMaterialBudget(t *testing.T) {
	t.Parallel()
	f := buildRemovalFixture(t, removalOptions{})
	for _, requests := range []bool{false, true} {
		b := removalBudget()
		if requests {
			b.Material.MaxRequests--
		} else {
			b.Material.MaxChunks--
		}
		out, err := nexttrust.RunCandidateFixtureRemoval(t.Context(), f.fixture.reader, &f.input, b)
		if out != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
			t.Fatal(out, err)
		}
	}
}
