package nexttrust_test

import (
	"bytes"
	"crypto/hpke"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"math/bits"
	"sort"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type seriesTreeChild struct {
	id    nextwire.ObjectID
	pub   hpke.PublicKey
	index uint64
}
type seriesTreeNode struct {
	child seriesTreeChild
	raw   []byte
	refs  []nextwire.ObjectID
}
type seriesTreeFixture struct {
	tree  admissionTreeFixture
	nodes map[fixtureNodePosition]seriesTreeNode
}

// Reuse exact unchanged subtree records, but refresh every ancestor
// along the changed path and the scope root at each monotonic admission.
func seriesTree(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, members []fixtureMember, depth, gen uint64, secret []byte, prior *seriesTreeFixture) seriesTreeFixture {
	t.Helper()
	authority := members[0].device.id
	out := seriesTreeFixture{tree: admissionTreeFixture{leaves: make(map[uint64]admissionLeaf)}, nodes: make(map[fixtureNodePosition]seriesTreeNode)}
	var children []seriesTreeChild
	for i := range members {
		m := &members[i]
		var leaf admissionLeaf
		var exists bool
		if prior != nil {
			leaf, exists = prior.tree.leaves[m.slot]
		}
		if !exists {
			leaf = admissionNewLeaf(t, r, scope, authority, m)
		}
		out.tree.leaves[m.slot] = leaf
		out.tree.objects = append(out.tree.objects, leaf.object)
		children = append(children, seriesTreeChild{id: leaf.id, pub: leaf.public, index: m.slot})
	}
	sort.Slice(children, func(i, j int) bool { return children[i].index < children[j].index })
	refs := make(map[fixtureNodePosition]nextwire.ObjectID)
	for h := uint64(1); h < depth; h++ {
		parents := []seriesTreeChild{}
		for start := 0; start < len(children); {
			index := children[start].index / 4
			end := start + 1
			for end < len(children) && children[end].index/4 == index {
				end++
			}
			pos := fixtureNodePosition{depth - h, index}
			var old seriesTreeNode
			if prior != nil {
				old = prior.nodes[pos]
			}
			node := seriesParent(t, r, scope, authority, children[start:end], old, h, index, gen)
			out.nodes[pos] = node
			refs[pos] = node.child.id
			out.tree.objects = append(out.tree.objects, node.raw)
			parents = append(parents, node.child)
			start = end
		}
		children = parents
	}
	seals := []any{}
	for i := range children {
		c := &children[i]
		seals = append(seals, seriesSeal(t, r, scope, c, secret, gen, depth, 0, c.index))
	}
	raw, id := fixturePack(t, r, scope, nextwire.TreeRoot, fixtureEncode(t, []any{gen, depth, seals, authority}))
	paths, pathID := fixtureSparsePaths(t, r, scope, members, id, refs, multiFixtureOptions{depth: depth, indexed: true})
	out.tree.objects = append(append(out.tree.objects, raw), paths...)
	out.tree.tree = id
	out.tree.paths = pathID
	return out
}
func seriesParent(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, authority nextwire.DeviceID, children []seriesTreeChild, old seriesTreeNode, h, index, gen uint64) seriesTreeNode {
	t.Helper()
	refs := make([]nextwire.ObjectID, 0, len(children))
	for i := range children {
		refs = append(refs, children[i].id)
	}
	same := len(refs) == len(old.refs)
	if same {
		for i := range refs {
			if refs[i] != old.refs[i] {
				same = false
				break
			}
		}
	}
	if same && old.raw != nil {
		return old
	}
	seed := fixtureTreeSecret(gen*100+h, index)
	key, err := hpke.MLKEM768X25519().DeriveKeyPair(seed[:])
	if err != nil {
		t.Fatal(err)
	}
	seals := []any{}
	for i := range children {
		c := &children[i]
		seals = append(seals, seriesSeal(t, r, scope, c, seed[:], gen, h, index, c.index%4))
	}
	raw, id := fixturePack(t, r, scope, nextwire.TreeNode, fixtureEncode(t, []any{gen, h, index, key.PublicKey().Bytes(), seals, authority}))
	return seriesTreeNode{child: seriesTreeChild{id: id, pub: key.PublicKey(), index: index}, raw: raw, refs: refs}
}
func seriesSeal(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, child *seriesTreeChild, secret []byte, gen, h, index, slot uint64) []any {
	t.Helper()
	ws := r.Workspace()
	info := append([]byte("enbu.tree.v1"), ws[:]...)
	info = append(info, scope[:]...)
	for _, n := range []uint64{gen, h, index, slot} {
		info = binary.BigEndian.AppendUint64(info, n)
	}
	enc, sender, err := hpke.NewSender(child.pub, hpke.HKDFSHA384(), hpke.AES256GCM(), info)
	if err != nil {
		t.Fatal(err)
	}
	ct, err := sender.Seal(nil, secret)
	if err != nil {
		t.Fatal(err)
	}
	return []any{slot, child.id, enc, ct}
}
func seriesPeople(members []fixtureMember) [][]nextwire.RosterPerson {
	pages := make([][]nextwire.RosterPerson, 2)
	for i := range members {
		m := &members[i]
		p := nextwire.RosterPerson{ID: m.person, Name: "fixture", Rights: m.rights, Leaf: &m.slot, Devices: []nextwire.RosterDevice{{Device: m.device.id, Approval: nextwire.ApprovalID{m.person[0]}, State: nextwire.ActiveDevice}}}
		page := 0
		if m.person[0] == 200 {
			page = 1
		}
		pages[page] = append(pages[page], p)
	}
	return pages
}
func seriesGeneration(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, members []fixtureMember, depth, gen uint64, prior *admissionGeneration, priorTree *seriesTreeFixture) (admissionGeneration, seriesTreeFixture) {
	t.Helper()
	secret := bytes.Repeat([]byte{byte(5 + gen)}, 32)
	key := admissionDataKey(t, r, scope, gen, secret)
	var oldPages []admissionPage
	if prior != nil {
		oldPages = prior.roster.pages
	}
	roster := admissionRoster(t, r, scope, gen, key, seriesPeople(members), oldPages, admissionOptions{})
	tree := seriesTree(t, r, scope, members, depth, gen, secret, priorTree)
	seats, seatsID := fixtureGroupedSeats(t, r, scope, members, 64)
	return admissionGeneration{root: r, scope: scope, gen: gen, key: key, roster: roster, tree: tree.tree, seats: seats, seatsID: seatsID}, tree
}

type seriesAdmissionFixture struct {
	fixture    candidateBuilt
	input      nexttrust.CandidateFixtureAdmissionSeriesInput
	newObjects []int
	version    nextwire.VersionID
	digest     artifact.Digest
}
type seriesFixtureSetup struct {
	root              *nexttrust.RootProof
	rootRef, grantRef nextwire.RecordRef
	authority         fixtureMember
	participants      []fixtureMember
	members           []fixtureMember
	generation        admissionGeneration
	tree              seriesTreeFixture
	anchor            *nextwire.Anchor
	refs              []nextwire.RecordRef
	bundles           []nexttrust.CandidateFixtureBundle
	candidate         nextwire.SnapshotCandidate
	unique            map[nextwire.ObjectID]bool
	newObjects        []int
	depth             uint64
	materialPacks     [][]byte
	badSkipStep       int
}

func seriesFixtureInitial(t *testing.T, n int) *seriesFixtureSetup {
	t.Helper()
	depth := uint64(3) // 64 leaves, 60 new+2 initial
	authority, pair := fixtureDeviceSeed(t, 1)
	other, otherPair := fixtureDeviceSeed(t, 200)
	admin := fixtureMember{device: authority, pair: pair, person: nextwire.PersonID{1}, slot: 0, rights: []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}}
	unaffected := fixtureMember{device: other, pair: otherPair, person: nextwire.PersonID{200}, slot: 63, rights: []nextwire.RosterRight{nextwire.ReadRight}}
	members := []fixtureMember{admin, unaffected}
	participants := make([]fixtureMember, n)
	for i := range participants {
		d, p := fixtureDeviceSeed(t, byte(i+2))
		participants[i] = fixtureMember{device: d, pair: p, person: nextwire.PersonID{byte(i + 2)}, slot: uint64(i + 1), rights: []nextwire.RosterRight{nextwire.ReadRight}}
	}
	rootRaw, rootRef := signed(t, nextwire.RootStatement, rootBody(t, nil, 1, rootSigner(authority, false)), authority)
	root, err := nexttrust.CheckGenesis(rootRef, rootRaw, limit)
	if err != nil {
		t.Fatal(err)
	}
	scope := nextwire.ScopeID{1}
	gen, tree := seriesGeneration(t, root, scope, members, depth, 1, nil, nil)
	membership := gen.roster.membership
	grantBody, _, err := nextwire.EncodeGrantBody(&nextwire.Grant{Workspace: root.Workspace(), Scope: scope, Root: rootRef, Term: 1, Authority: authority.id, Membership: &membership}, limit)
	if err != nil {
		t.Fatal(err)
	}
	grantRaw, grantRef := signed(t, nextwire.GrantStatement, grantBody, authority)
	a := &nextwire.Anchor{Workspace: root.Workspace(), Scope: scope, Grant: grantRef, Keys: gen.keys(rootRef, []nextwire.RecordRef{})}
	snap, history, cov := admissionAnchorPacks(t, &gen, a, []nextwire.SnapshotCandidate{}, []nextwire.StatementID{}, 90)
	aBody, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	aRaw, aRef := signed(t, nextwire.AnchorStatement, aBody, authority)
	bundles := []nexttrust.CandidateFixtureBundle{
		{Role: nexttrust.CandidateFixtureRootRecord, Owner: rootRef, Objects: [][]byte{rootRaw}},
		{Role: nexttrust.CandidateFixtureGrantRecord, Owner: grantRef, Objects: [][]byte{grantRaw, authority.wire}},
		{Role: nexttrust.CandidateFixtureAnchorControl, Owner: aRef, Objects: gen.control(aRaw, other.wire)},
		{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: aRef, Objects: [][]byte{snap, history}},
		{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: aRef, Objects: [][]byte{cov}},
	}
	s := &seriesFixtureSetup{root: root, rootRef: rootRef, grantRef: grantRef, authority: admin, participants: participants, members: members, generation: gen, tree: tree, anchor: a, refs: []nextwire.RecordRef{aRef}, bundles: bundles, unique: make(map[nextwire.ObjectID]bool), depth: depth, badSkipStep: -1}
	s.countObjects(bundles)
	return s
}
func (s *seriesFixtureSetup) countObjects(bundles []nexttrust.CandidateFixtureBundle) int {
	n := 0
	for i := range bundles {
		for _, raw := range bundles[i].Objects {
			id := nextwire.ObjectID(sha512.Sum384(raw))
			if !s.unique[id] {
				s.unique[id] = true
				n++
			}
		}
	}
	return n
}
func (s *seriesFixtureSetup) step(t *testing.T, i int) {
	t.Helper()
	prev := s.refs[len(s.refs)-1]
	covered := []nextwire.StatementID{}
	if i == 0 {
		creation := nextwire.Creation{Anchor: prev, Nonce: artifact.ID{1}}
		raw := []byte{0, 255, 1, 0, 2, 254, 3, 4, 5, 0, 0, 6, 7, 8, 9, 10, 11}
		dek := bytes.Repeat([]byte{33}, 32)
		pack, id := fixtureMaterialPack(t, s.root, s.generation.scope, dek, raw, 96)
		s.materialPacks = [][]byte{pack}
		value := replayValue("stable existing binary")
		value.Material = nextwire.ArtifactMaterial{Blob: &nextwire.BlobMaterial{Size: uint64(len(raw)), SHA384: artifact.Digest(sha512.Sum384(raw)), DEK: dek, Chunks: []nextwire.ObjectID{id}}}
		edit := nextwire.Edit{Artifact: nextwire.CreatedArtifactID(creation), Create: &creation, Observed: []nextwire.VersionID{}, Value: value}
		commit, ref := fixtureWrite(t, s.root, s.generation.scope, prev, s.authority.device, s.generation.key, 93, edit)
		commit.Objects = append(commit.Objects, s.materialPacks...)
		s.bundles = append(s.bundles, commit)
		s.countObjects([]nexttrust.CandidateFixtureBundle{commit})
		s.candidate = nextwire.SnapshotCandidate{Version: nextwire.VersionID{Artifact: edit.Artifact, Commit: ref.Statement}, Value: value, Author: s.authority.device.id}
		covered = append(covered, ref.Statement)
	}
	p := s.participants[i]
	// Maintain sorted person order; unaffected person remains last.
	s.members = append(s.members[:len(s.members)-1], p, s.members[len(s.members)-1])
	gen, tree := seriesGeneration(t, s.root, s.generation.scope, s.members, s.depth, uint64(i+2), &s.generation, &s.tree)
	seq := uint64(i + 1)
	skips := make([]nextwire.RecordRef, bits.Len64(seq))
	for j := range skips {
		skips[j] = s.refs[seq-(1<<j)]
	}
	if i == s.badSkipStep && len(skips) > 1 {
		skips[1] = prev
	}
	cut := &nextwire.Anchor{Workspace: s.root.Workspace(), Scope: s.generation.scope, Grant: s.grantRef, Seq: seq, Previous: &prev, Horizon: &prev, Keys: gen.keys(s.rootRef, skips)}
	snap, history, cov := admissionAnchorPacks(t, &gen, cut, []nextwire.SnapshotCandidate{s.candidate}, covered, 100)
	aBody, _, err := nextwire.EncodeAnchorBody(cut, limit)
	if err != nil {
		t.Fatal(err)
	}
	raw, ref := signed(t, nextwire.AnchorStatement, aBody, s.authority.device)
	bundles := []nexttrust.CandidateFixtureBundle{
		{Role: nexttrust.CandidateFixtureAnchorControl, Owner: ref, Objects: gen.control(raw, p.device.wire)},
		{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: ref, Objects: append([][]byte{snap, history}, s.materialPacks...)},
		{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: ref, Objects: [][]byte{cov}},
	}
	s.newObjects = append(s.newObjects, s.countObjects(bundles))
	s.bundles = append(s.bundles, bundles...)
	s.generation, s.tree, s.anchor = gen, tree, cut
	s.refs = append(s.refs, ref)
}
func buildSeriesAdmission(t *testing.T, n int) seriesAdmissionFixture {
	t.Helper()
	return buildSeriesAdmissionFault(t, n, -1)
}
func buildSeriesAdmissionFault(t *testing.T, n, badSkipStep int) seriesAdmissionFixture {
	t.Helper()
	s := seriesFixtureInitial(t, n)
	s.badSkipStep = badSkipStep
	for i := range n {
		s.step(t, i)
	}
	store, loc, err := nexttrust.BuildCandidateFixtureReader(s.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: len(s.bundles), MaxObjects: 10000, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	in := nexttrust.CandidateFixtureAdmissionSeriesInput{Initial: nexttrust.CandidateFixtureInput{Genesis: s.rootRef, Root: loc[0], Grant: loc[1], Anchor: loc[2], Snapshot: loc[3], Device: s.authority.device.id, Identity: s.authority.pair.Identity, PathMode: nexttrust.CandidateFixtureSparseIndexedPath}}
	for i := range n {
		start := 6 + i*3
		var commits []nexttrust.CandidateFixtureLocator
		if i == 0 {
			commits = loc[5:6]
		}
		p := &s.participants[i]
		in.Admissions = append(in.Admissions, nexttrust.CandidateFixtureReaderAdmission{Participant: p.device.id, Identity: p.pair.Identity, Commits: commits, Cut: nexttrust.CandidateFixtureCut{Anchor: loc[start], Snapshot: loc[start+1], Coverage: loc[start+2]}})
	}
	return seriesAdmissionFixture{fixture: candidateBuilt{reader: store, bundles: s.bundles, locators: loc}, input: in, newObjects: s.newObjects, version: s.candidate.Version, digest: s.candidate.Value.Material.Blob.SHA384}
}
func TestCandidateActualAdmissionSeriesLocalReads(t *testing.T) {
	t.Parallel()
	for _, n := range []int{6, 60} {
		f := buildSeriesAdmission(t, n)
		reader, registry := newFixtureOCIReader(t, &f.fixture, fixtureOCIOptions{})
		out, err := nexttrust.RunCandidateFixtureAdmissionSeries(t.Context(), reader, &f.input, &nexttrust.CandidateFixtureAdmissionSeriesBudget{Fixture: candidateBudget, MaxAdmissions: 60})
		if err != nil || out == nil || out.AddedDevices != n || out.FinalGeneration != uint64(n+1) || out.InitialBootstrapPages != 2 || len(out.AdmissionObjectReads) != n {
			t.Fatal(out, err)
		}
		minReads, maxReads := 1000, 0
		minNew, maxNew := 1000, 0
		for i := range out.Admissions {
			a := &out.Admissions[i]
			if a.OldBootstrapPages != 2 && i == 0 || a.OldBootstrapPages != 0 && i > 0 || !a.KeySeparated || !a.RootSecretChanged || a.ChangedRosterPages != 1 || a.CheckedPageKeyWraps != 2 || a.PreservedBlobDescriptors != 1 || a.NewContinuingRolePages != 1 || a.NewParticipantRolePages != 1 || a.ContinuingHPKEOpens != 3 || a.ParticipantHPKEOpens != 3 || a.NewGeneration != uint64(i+2) {
				t.Fatal(a)
			}
			minReads = min(minReads, out.AdmissionObjectReads[i])
			maxReads = max(maxReads, out.AdmissionObjectReads[i])
			minNew = min(minNew, f.newObjects[i])
			maxNew = max(maxNew, f.newObjects[i])
		}
		m, b, other := registry.counts()
		total := out.InitialObjectReads
		for _, v := range out.AdmissionObjectReads {
			total += v
		}
		if b != total || other != 0 || maxReads > 32 || maxNew > 15 {
			t.Fatal(m, b, other, total, minReads, maxReads, minNew, maxNew)
		}
		t.Logf("%d actual admissions, gen=%d, %d manifest/%d blob GETs; initial=%d object reads, per-admission=%d..%d object reads; %d..%d synthetic new object IDs (not writes)", n, out.FinalGeneration, m, b, out.InitialObjectReads, minReads, maxReads, minNew, maxNew)
	}
}

func TestCandidateAdmissionSeriesFinalReaderRetainedMaterial(t *testing.T) {
	t.Parallel()
	f := buildSeriesAdmission(t, 6)
	reader, registry := newFixtureOCIReader(t, &f.fixture, fixtureOCIOptions{})
	budget := &nexttrust.CandidateFixtureAdmissionSeriesBudget{Fixture: materialBudgetForTest(), MaxAdmissions: 6}
	if out, err := nexttrust.RunCandidateFixtureAdmissionSeries(t.Context(), reader, &f.input, budget); err != nil || out == nil || len(out.Admissions[5].SelectedParticipantMaterial) != 0 {
		t.Fatal(out, err)
	}
	m, b, other := registry.counts()
	req := materialFull(f.version)
	req.Source = nexttrust.CandidateMaterialSuccessorRoot
	f.input.Admissions[5].MaterialReads = []nexttrust.CandidateFixtureMaterialRequest{req}
	out, err := nexttrust.RunCandidateFixtureAdmissionSeries(t.Context(), reader, &f.input, budget)
	if err != nil || out == nil || len(out.Admissions[5].SelectedParticipantMaterial) != 1 {
		t.Fatal(out, err)
	}
	material := out.Admissions[5].SelectedParticipantMaterial[0]
	if material.Digest != f.digest || material.FetchedChunks != 1 || material.VerifiedBytes != 17 {
		t.Fatal(material)
	}
	m2, b2, other2 := registry.counts()
	if m2 != 2*m || b2 != 2*b+1 || other != 0 || other2 != 0 {
		t.Fatal(m, b, m2, b2, other, other2)
	}
}

func TestCandidateAdmissionSeriesRejectsRepeatedParticipantAndRetainedSkip(t *testing.T) {
	t.Parallel()
	budget := &nexttrust.CandidateFixtureAdmissionSeriesBudget{Fixture: candidateBudget, MaxAdmissions: 6}
	f := buildSeriesAdmission(t, 3)
	f.input.Admissions[1].Participant = f.input.Admissions[0].Participant
	f.input.Admissions[1].Identity = f.input.Admissions[0].Identity
	if out, err := nexttrust.RunCandidateFixtureAdmissionSeries(t.Context(), f.fixture.reader, &f.input, budget); out != nil || !errors.Is(err, nexttrust.ErrCandidateMembershipTransition) {
		t.Fatal(out, err)
	}
	bad := buildSeriesAdmissionFault(t, 3, 1)
	if out, err := nexttrust.RunCandidateFixtureAdmissionSeries(t.Context(), bad.fixture.reader, &bad.input, budget); out != nil || !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(out, err)
	}
	budget.MaxAdmissions = 2
	f = buildSeriesAdmission(t, 3)
	if out, err := nexttrust.RunCandidateFixtureAdmissionSeries(t.Context(), f.fixture.reader, &f.input, budget); out != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(out, err)
	}
}
