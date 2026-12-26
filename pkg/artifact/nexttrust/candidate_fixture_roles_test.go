package nexttrust_test

import (
	"bytes"
	"crypto/hpke"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"sort"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type fixtureExtraDevice struct {
	device   testDevice
	pair     *age.KeyPair
	approval nextwire.ApprovalID
}

type fixtureMember struct {
	device testDevice
	pair   *age.KeyPair
	person nextwire.PersonID
	slot   uint64
	rights []nextwire.RosterRight
	extra  []fixtureExtraDevice
}
type multiFixtureOptions struct {
	readOnlyAuthor, wrongAuthority, wrongReaderPerson                                             bool
	depth                                                                                         uint64
	wrongTreeKey, wrongTreeLink, omitTreeNode, duplicateTreeSlot, wrongTreeDepth                  bool
	indexed, positional, wrongHint, missingHint, missingPathPage, duplicateOrdinal, wrongPageRoot bool
	count                                                                                         int
}

func multiMembers(t *testing.T, opt multiFixtureOptions) []fixtureMember {
	t.Helper()
	n := opt.count
	if n == 0 {
		n = 3
	}
	members := make([]fixtureMember, n)
	for i := range members {
		var d testDevice
		var pair *age.KeyPair
		var person nextwire.PersonID
		if n < 256 {
			d, pair = fixtureDeviceSeed(t, byte(i+1))
			person = nextwire.PersonID{byte(i + 1)}
		} else {
			seed := sha256.Sum256(binary.BigEndian.AppendUint64([]byte("synthetic signer"), uint64(i+1)))
			d, pair = fixtureDeviceBytes(t, seed[:])
			binary.BigEndian.PutUint64(person[8:], uint64(i+1))
		}
		rights := []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}
		if i == 1 || i == 2 && opt.readOnlyAuthor {
			rights = []nextwire.RosterRight{nextwire.ReadRight}
		}
		slot := uint64(i)
		if opt.depth > 1 && opt.count == 0 {
			slot = uint64(i)<<(2*(opt.depth-1)) | 3
		}
		members[i] = fixtureMember{device: d, pair: pair, person: person, slot: slot, rights: rights}
	}
	if n > 3 {
		members[1].slot, members[n-1].slot = members[n-1].slot, members[1].slot
	}
	return members
}

func multiTree(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, members []fixtureMember, secret []byte, opt multiFixtureOptions) ([][]byte, nextwire.ObjectID, nextwire.ObjectID) {
	t.Helper()
	if opt.count > 3 && opt.depth > 1 {
		return completeFixtureTree(t, r, scope, members, secret, opt)
	}
	if opt.depth > 1 {
		return deepFixtureTree(t, r, scope, members, secret, opt)
	}
	t.Helper()
	authority := members[0].device.id
	objects := make([][]byte, 0, len(members)+2)
	seals := make([]any, 0, len(members))
	for i := range members {
		m := &members[i]
		seed := bytes.Repeat([]byte{byte(20 + i)}, 32)
		priv, err := hpke.MLKEM768X25519().DeriveKeyPair(seed)
		if err != nil {
			t.Fatal(err)
		}
		wrap, err := age.EncryptForPublicKeys(seed, []string{m.device.card.Recipient})
		if err != nil {
			t.Fatal(err)
		}
		person := m.person
		if i == 1 && opt.wrongReaderPerson {
			person = members[2].person
		}
		leafPlain := fixtureEncode(t, []any{m.slot, person, priv.PublicKey().Bytes(), []any{[]any{m.device.id, wrap}}, authority})
		leaf, leafID := fixturePack(t, r, scope, nextwire.TreeLeaf, leafPlain)
		objects = append(objects, leaf)
		ws := r.Workspace()
		info := append([]byte("enbu.tree.v1"), ws[:]...)
		info = append(info, scope[:]...)
		for _, n := range []uint64{1, 1, 0, m.slot} {
			info = binary.BigEndian.AppendUint64(info, n)
		}
		enc, sender, err := hpke.NewSender(priv.PublicKey(), hpke.HKDFSHA256(), hpke.AES256GCM(), info)
		if err != nil {
			t.Fatal(err)
		}
		ct, err := sender.Seal(nil, secret)
		if err != nil {
			t.Fatal(err)
		}
		seals = append(seals, []any{m.slot, leafID, enc, ct})
	}
	root, rootID := fixturePack(t, r, scope, nextwire.TreeRoot, fixtureEncode(t, []any{uint64(1), uint64(1), seals, authority}))
	if opt.positional {
		opt.depth = 1
		paths, pathID := fixtureSparsePaths(t, r, scope, members, rootID, nil, opt)
		return append(append(objects, root), paths...), rootID, pathID
	}
	path, pathID := fixturePack(t, r, scope, nextwire.PathIndex, fixtureEncode(t, []any{[]any{}, []any{}}))
	return append(objects, root, path), rootID, pathID
}

func multiSeats(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, members []fixtureMember) ([][]byte, nextwire.ObjectID) {
	t.Helper()
	pageSize := 1
	if len(members) >= 256 {
		pageSize = 64
	}
	return fixtureGroupedSeats(t, r, scope, members, pageSize)
}
func fixtureGroupedSeats(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, members []fixtureMember, pageSize int) ([][]byte, nextwire.ObjectID) {
	t.Helper()
	objects := make([][]byte, 0, len(members)+1)
	refs := make([]nextwire.SeatRef, 0, len(members))
	seats := make([]nextwire.Seat, 0, len(members))
	for i := range members {
		m := &members[i]
		seats = append(seats, nextwire.Seat{Device: m.device.id, Leaf: &m.slot})
		for _, x := range m.extra {
			seats = append(seats, nextwire.Seat{Device: x.device.id, Leaf: &m.slot})
		}
	}
	sort.Slice(seats, func(i, j int) bool { return bytes.Compare(seats[i].Device[:], seats[j].Device[:]) < 0 })
	for i := 0; i < len(seats); i += pageSize {
		end := min(i+pageSize, len(seats))
		plain, err := nextwire.EncodeSeatPage(seats[i:end], limit)
		if err != nil {
			t.Fatal(err)
		}
		page, id := fixturePack(t, r, scope, nextwire.SeatPage, plain)
		objects = append(objects, page)
		refs = append(refs, nextwire.SeatRef{First: nextwire.DeviceSeatFence(seats[i].Device), Page: id})
	}
	sort.Slice(refs, func(i, j int) bool { return bytes.Compare(refs[i].First[:], refs[j].First[:]) < 0 })
	plain, err := nextwire.EncodeSeatIndex(refs, limit)
	if err != nil {
		t.Fatal(err)
	}
	index, id := fixturePack(t, r, scope, nextwire.SeatIndex, plain)
	return append(objects, index), id
}

func multiRoster(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, members []fixtureMember, key []byte) ([][]byte, nextwire.ObjectID, nextwire.MembershipDigest) {
	t.Helper()
	refs := make([]nextwire.RosterRef, 0, len(members))
	objects, pages := make([][]byte, 0, len(members)+1), make([][]byte, 0, len(members))
	ws := r.Workspace()
	wrapContext := append([]byte{}, ws[:]...)
	wrapContext = append(wrapContext, scope[:]...)
	wrapContext = binary.BigEndian.AppendUint64(wrapContext, 1)
	wrapKey := key
	pageSize := 1
	if len(members) >= 256 {
		pageSize = 64
	}
	for i := 0; i < len(members); i += pageSize {
		end := min(i+pageSize, len(members))
		people := make([]nextwire.RosterPerson, 0, end-i)
		for j := i; j < end; j++ {
			m := &members[j]
			devices := []nextwire.RosterDevice{{Device: m.device.id, Approval: nextwire.ApprovalID{1}, State: nextwire.ActiveDevice}}
			for _, x := range m.extra {
				devices = append(devices, nextwire.RosterDevice{Device: x.device.id, Approval: x.approval, State: nextwire.ActiveDevice})
			}
			people = append(people, nextwire.RosterPerson{ID: m.person, Name: "fixture", Rights: m.rights, Leaf: &m.slot, Devices: devices})
		}
		plain, err := nextwire.EncodeRosterPage(people, limit)
		if err != nil {
			t.Fatal(err)
		}
		p := i / pageSize
		pageKey := bytes.Repeat([]byte{byte(30 + p)}, 32)
		page, id := fixtureSealedPack(t, r, scope, nextwire.RosterPage, pageKey, plain, byte(40+p))
		aad := append([]byte("enbu.roster.v1"), wrapContext...)
		aad = append(aad, id[:]...)
		wrap := fixtureGCMSeal(t, wrapKey, aad, pageKey, byte(50+p))
		refs = append(refs, nextwire.RosterRef{First: people[0].ID, Page: id, Key: wrap})
		objects = append(objects, page)
		pages = append(pages, plain)
	}
	digest, err := nextwire.IndexedRosterCommitment(refs, pages, limit, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := nextwire.EncodeRosterIndex(refs, limit)
	if err != nil {
		t.Fatal(err)
	}
	index, id := fixtureSealedPack(t, r, scope, nextwire.RosterIndex, key, plain, 60)
	return append(objects, index), id, digest
}

func buildMultiFixture(t *testing.T, opt multiFixtureOptions) candidateBuilt {
	t.Helper()
	return buildMultiFixtureWithMembers(t, opt, multiMembers(t, opt))
}
func buildMultiFixtureWithMembers(t *testing.T, opt multiFixtureOptions, members []fixtureMember) candidateBuilt {
	t.Helper()
	authority, readerDevice, writer := members[0].device, members[1].device, members[2].device
	rootRaw, rootRef := signed(t, nextwire.RootStatement, rootBody(t, nil, 1, rootSigner(authority, false)), authority)
	r, err := nexttrust.CheckGenesis(rootRef, rootRaw, limit)
	if err != nil {
		t.Fatal(err)
	}
	scope := nextwire.ScopeID{1}
	secret := bytes.Repeat([]byte{10}, 32)
	ws := r.Workspace()
	info := append([]byte("enbu.data-key.v1"), ws[:]...)
	info = append(info, scope[:]...)
	info = binary.BigEndian.AppendUint64(info, 1)
	key := fixtureKey(t, secret, info)
	roster, rosterID, membership := multiRoster(t, r, scope, members, key)
	grantBody, _, err := nextwire.EncodeGrantBody(&nextwire.Grant{Workspace: ws, Scope: scope, Root: rootRef, Term: 1, Authority: authority.id, Membership: &membership}, limit)
	if err != nil {
		t.Fatal(err)
	}
	grantRaw, grantRef := signed(t, nextwire.GrantStatement, grantBody, authority)
	tree, treeID, pathID := multiTree(t, r, scope, members, secret, opt)
	seats, seatsID := multiSeats(t, r, scope, members)
	empty := []nextwire.SnapshotCandidate{}
	snapPlain, err := nextwire.EncodeSnapshot(empty, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	snap, snapID := fixtureSealedPack(t, r, scope, nextwire.Snapshot, key, snapPlain, 70)
	digest, err := nextwire.SuppliedSnapshotDigest(empty, scope, key, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	history, historyID := fixtureSealedPack(t, r, scope, nextwire.HistoryIndex, key, fixtureEncode(t, []any{[]any{}}), 71)
	coveragePlain, err := nextwire.EncodeCoverageDelta(emptyCov(), replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	coverage, coverageID := fixtureSealedPack(t, r, scope, nextwire.Coverage, key, coveragePlain, 72)
	a := &nextwire.Anchor{Workspace: ws, Scope: scope, Grant: grantRef, Snapshot: snapID, SnapshotDigest: digest, History: historyID, Coverage: coverageID, Keys: nextwire.KeysHead{Root: rootRef, Recovery: []nextwire.RecoverySeal{}, Roster: rosterID, Seats: seatsID, Tree: treeID, Paths: pathID, Generation: 1, Skips: []nextwire.RecordRef{}}}
	body, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	signer := authority
	if opt.wrongAuthority {
		signer = writer
	}
	anchorRaw, anchorRef := signed(t, nextwire.AnchorStatement, body, signer)
	control := [][]byte{anchorRaw}
	for i := 1; i < len(members); i++ {
		control = append(control, members[i].device.wire)
	}
	for i := range members {
		for _, x := range members[i].extra {
			control = append(control, x.device.wire)
		}
	}
	control = append(control, roster...)
	control = append(control, tree...)
	control = append(control, seats...)
	c := nextwire.Creation{Anchor: anchorRef, Nonce: artifact.ID{3}}
	aid := nextwire.CreatedArtifactID(c)
	edit := nextwire.Edit{Artifact: aid, Create: &c, Observed: []nextwire.VersionID{}, Value: replayValue("first")}
	first, firstRef := fixtureWrite(t, r, scope, anchorRef, writer, key, 73, edit)
	second, _ := fixtureWrite(t, r, scope, anchorRef, writer, key, 74, nextwire.Edit{Artifact: aid, Observed: []nextwire.VersionID{{Artifact: aid, Commit: firstRef.Statement}}, Value: replayValue("second")})
	bundles := []nexttrust.CandidateFixtureBundle{
		{Role: nexttrust.CandidateFixtureRootRecord, Owner: rootRef, Objects: [][]byte{rootRaw}},
		{Role: nexttrust.CandidateFixtureGrantRecord, Owner: grantRef, Objects: [][]byte{grantRaw, authority.wire}},
		{Role: nexttrust.CandidateFixtureAnchorControl, Owner: anchorRef, Objects: control},
		{Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: anchorRef, Objects: [][]byte{snap, history}},
		{Role: nexttrust.CandidateFixtureCoverageRoot, Owner: anchorRef, Objects: [][]byte{coverage}}, first, second,
	}
	extra := 0
	for i := range members {
		extra += len(members[i].extra)
	}
	store, loc, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 16, MaxObjects: 64 + 6*len(members) + extra, MaxBytes: (16 << 20) + extra*(8<<10)})
	if err != nil {
		t.Fatal(err)
	}
	return candidateBuilt{reader: store, bundles: bundles, locators: loc, in: nexttrust.CandidateFixtureInput{Genesis: rootRef, Root: loc[0], Grant: loc[1], Anchor: loc[2], Snapshot: loc[3], Commits: loc[5:], Device: readerDevice.id, Identity: members[1].pair.Identity, PathMode: fixturePathMode(opt)}}
}

func TestCandidateDistinctReaderWriterAuthorityBoundedPageLookup(t *testing.T) {
	t.Parallel()
	f := buildMultiFixture(t, multiFixtureOptions{})
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
	// Three pages for initial emergency commitment; reader and writer
	// each open only their selected page. Repeated writer uses cached role.
	if err != nil || out == nil || len(out.Applied) != 2 || len(out.Live) != 1 || out.BootstrapRosterPages != 3 || out.RoleRosterPages != 2 {
		t.Fatal(out, err)
	}
}
func TestCandidateDistinctRolesFailClosed(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		opt  multiFixtureOptions
	}{
		{"read-only writer", multiFixtureOptions{readOnlyAuthor: true}},
		{"wrong authority signature", multiFixtureOptions{wrongAuthority: true}},
		{"reader leaf points to wrong page", multiFixtureOptions{wrongReaderPerson: true}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := buildMultiFixture(t, c.opt)
			out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
			if out != nil || !errors.Is(err, artifact.ErrAuthority) {
				t.Fatal(out, err)
			}
		})
	}
}

func fixturePathMode(opt multiFixtureOptions) nexttrust.CandidateFixturePathMode {
	if opt.positional {
		return nexttrust.CandidateFixturePositionalIndexedPath
	}
	if opt.indexed {
		return nexttrust.CandidateFixtureSparseIndexedPath
	}
	return nexttrust.CandidateFixtureDirectPath
}
