package nexttrust_test

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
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
	"github.com/enbu-net/enbu/pkg/signing"
)

var candidateBudget = nexttrust.CandidateFixtureBudget{MaxRecordBytes: limit, MaxPackBytes: limit, MaxTreeDepth: 32, Payload: replayPayloadBudget, Replay: replayWorkBudget}

type candidateOptions struct {
	readOnly, wrongChangesKey, wrongSnapshotKey, wrongWrapAAD, wrongMembership, wrongPaths, cut, cutMissingCoverage, cutWrongCoverageKey, cutWrongSnapshot, cutChangedKeys bool
	material, omitMaterialChunk, wrongMaterialKey, wrongMaterialSize, wrongMaterialDigest, wrongMaterialScope                                                              bool
	sequenceCuts, sequenceRetention                                                                                                                                        int
	sequenceBadSkip, sequenceBadHorizon, sequenceBadCoverage                                                                                                               bool
}
type candidateBuilt struct {
	reader                      *nexttrust.CandidateFixtureReader
	bundles                     []nexttrust.CandidateFixtureBundle
	locators                    []nexttrust.CandidateFixtureLocator
	in                          nexttrust.CandidateFixtureInput
	expected                    []nextwire.SnapshotCandidate
	digest                      nextwire.SnapshotDigest
	pending                     nextwire.StatementID
	materialVersion             nextwire.VersionID
	materialFull, materialRange nextwire.Digest
	materialSize                uint64
	sequence                    *nexttrust.CandidateFixtureSequenceInput
}

func fixtureKey(t *testing.T, ikm, info []byte) []byte {
	t.Helper()
	k, err := hkdf.Key(sha256.New, ikm, nil, string(info), 32)
	if err != nil {
		t.Fatal(err)
	}
	return k
}
func fixtureGCMSeal(t *testing.T, key, aad, plain []byte, marker byte) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	// Synthetic fixture-only deterministic nonce. Include AAD and plaintext to
	// distinguish different messages sharing one key and reused fixture marker.
	h := sha256.New()
	h.Write([]byte{marker})
	h.Write(aad)
	h.Write(plain)
	nonce := h.Sum(nil)[:aead.NonceSize()]
	return aead.Seal(append([]byte(nil), nonce...), nonce, plain, aad)
}
func fixtureEncode(t *testing.T, v any) []byte {
	t.Helper()
	wire, err := artifact.EncodeBounded(v, limit)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}
func fixturePack(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, kind nextwire.ContentKind, payload []byte) ([]byte, nextwire.ObjectID) {
	t.Helper()
	return seatPack(t, r, scope, kind, payload)
}
func fixtureSealedPack(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, kind nextwire.ContentKind, base, plain []byte, marker byte) ([]byte, nextwire.ObjectID) {
	t.Helper()
	aad := fixtureEncode(t, []any{"enbu.pack", uint64(1), r.Workspace(), scope, kind})
	return fixturePack(t, r, scope, kind, fixtureGCMSeal(t, base, aad, plain, marker))
}
func fixtureDevice(t *testing.T) (testDevice, *age.KeyPair) {
	t.Helper()
	return fixtureDeviceSeed(t, 1)
}
func fixtureDeviceSeed(t *testing.T, marker byte) (testDevice, *age.KeyPair) {
	t.Helper()
	return fixtureDeviceBytes(t, bytes.Repeat([]byte{marker}, signing.SoftwareSeedSize))
}
func fixtureDeviceBytes(t *testing.T, seed []byte) (testDevice, *age.KeyPair) {
	t.Helper()
	pair, err := age.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	signer, err := signing.NewSoftwareSigner(seed)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = signer.Close() })
	wire, id, err := nextwire.EncodeDeviceCard(signer.Public(), pair.PublicKey, limit)
	if err != nil {
		t.Fatal(err)
	}
	card, found, err := nextwire.DecodeDeviceCard(wire, limit)
	if err != nil || found != id {
		t.Fatal(found, err)
	}
	return testDevice{card: card, wire: wire, id: id, signer: signer}, pair
}

func fixtureTree(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, d testDevice, person nextwire.PersonID, gen uint64, seed, secret []byte, wrongPaths bool) ([][]byte, nextwire.ObjectID, nextwire.ObjectID) {
	t.Helper()
	priv, err := hpke.MLKEM768X25519().DeriveKeyPair(seed)
	if err != nil {
		t.Fatal(err)
	}
	wrap, err := age.EncryptForPublicKeys(seed, []string{d.card.Recipient})
	if err != nil {
		t.Fatal(err)
	}
	leafPlain := fixtureEncode(t, []any{uint64(0), person, priv.PublicKey().Bytes(), []any{[]any{d.id, wrap}}, d.id})
	leafPack, leafID := fixturePack(t, r, scope, nextwire.TreeLeaf, leafPlain)
	workspace := r.Workspace()
	info := append([]byte("enbu.tree.v1"), workspace[:]...)
	info = append(info, scope[:]...)
	for _, n := range []uint64{gen, 1, 0, 0} {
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
	rootPlain := fixtureEncode(t, []any{gen, uint64(1), []any{[]any{uint64(0), leafID, enc, ct}}, d.id})
	rootPack, rootID := fixturePack(t, r, scope, nextwire.TreeRoot, rootPlain)
	pathPayload := []any{[]any{}, []any{}}
	if wrongPaths {
		pathPayload[1] = []any{leafID}
	}
	pathPack, pathID := fixturePack(t, r, scope, nextwire.PathIndex, fixtureEncode(t, pathPayload))
	return [][]byte{leafPack, rootPack, pathPack}, rootID, pathID
}
func fixtureSeats(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, d testDevice) ([][]byte, nextwire.ObjectID) {
	t.Helper()
	leaf := uint64(0)
	plain, err := nextwire.EncodeSeatPage([]nextwire.Seat{{Device: d.id, Leaf: &leaf}}, limit)
	if err != nil {
		t.Fatal(err)
	}
	page, pageID := fixturePack(t, r, scope, nextwire.SeatPage, plain)
	indexPlain, err := nextwire.EncodeSeatIndex([]nextwire.SeatRef{{First: nextwire.DeviceSeatFence(d.id), Page: pageID}}, limit)
	if err != nil {
		t.Fatal(err)
	}
	index, indexID := fixturePack(t, r, scope, nextwire.SeatIndex, indexPlain)
	return [][]byte{page, index}, indexID
}
func fixtureRoster(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, d testDevice, person nextwire.PersonID, gen uint64, scopeKey []byte, opt candidateOptions) ([][]byte, nextwire.ObjectID, nextwire.MembershipDigest) {
	t.Helper()
	leaf := uint64(0)
	rights := []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}
	if opt.readOnly {
		rights = []nextwire.RosterRight{nextwire.ReadRight}
	}
	p := nextwire.RosterPerson{ID: person, Name: "fixture", Rights: rights, Leaf: &leaf, Devices: []nextwire.RosterDevice{{Device: d.id, Approval: nextwire.ApprovalID{1}, State: nextwire.ActiveDevice}}}
	pagePlain, err := nextwire.EncodeRosterPage([]nextwire.RosterPerson{p}, limit)
	if err != nil {
		t.Fatal(err)
	}
	membership, err := nextwire.RosterCommitment([][]byte{pagePlain}, limit, limit)
	if err != nil {
		t.Fatal(err)
	}
	pageKey := bytes.Repeat([]byte{6}, 32)
	pagePack, pageID := fixtureSealedPack(t, r, scope, nextwire.RosterPage, pageKey, pagePlain, 1)
	workspace := r.Workspace()
	wrapContext := append([]byte{}, workspace[:]...)
	wrapContext = append(wrapContext, scope[:]...)
	wrapContext = binary.BigEndian.AppendUint64(wrapContext, gen)
	wrapKey := scopeKey
	id := pageID
	if opt.wrongWrapAAD {
		id[0] ^= 1
	}
	aad := append([]byte("enbu.roster.v1"), wrapContext...)
	aad = append(aad, id[:]...)
	wrapped := fixtureGCMSeal(t, wrapKey, aad, pageKey, 2)
	indexPlain, err := nextwire.EncodeRosterIndex([]nextwire.RosterRef{{First: person, Page: pageID, Key: wrapped}}, limit)
	if err != nil {
		t.Fatal(err)
	}
	indexPack, indexID := fixtureSealedPack(t, r, scope, nextwire.RosterIndex, scopeKey, indexPlain, 3)
	if opt.wrongMembership {
		membership[0] ^= 1
	}
	return [][]byte{pagePack, indexPack}, indexID, membership
}

func fixtureWrite(t *testing.T, r *nexttrust.RootProof, scope nextwire.ScopeID, pin nextwire.RecordRef, d testDevice, key []byte, marker byte, edits ...nextwire.Edit) (nexttrust.CandidateFixtureBundle, nextwire.RecordRef) {
	t.Helper()
	plain, err := nextwire.EncodeChangesPayload(&nextwire.ChangesPayload{ObservedAnchor: pin, Edits: edits}, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	pack, id := fixtureSealedPack(t, r, scope, nextwire.Changes, key, plain, marker)
	body, _, err := nextwire.EncodeCommitBody(r.Workspace(), scope, pin, d.id, id, limit)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := nextwire.SignStatement(nextwire.CommitStatement, body, d.card, d.signer, limit)
	if err != nil {
		t.Fatal(err)
	}
	wire, ref, err := nextwire.EncodeCommitEnvelope(body, sig, limit)
	if err != nil {
		t.Fatal(err)
	}
	return nexttrust.CandidateFixtureBundle{Role: nexttrust.CandidateFixtureCommitRoot, Owner: ref, Objects: [][]byte{wire, pack}}, ref
}

func buildCandidateFixture(t *testing.T, opt candidateOptions) candidateBuilt {
	t.Helper()
	device, pair := fixtureDevice(t)
	rootRaw, rootRef := signed(t, nextwire.RootStatement, rootBody(t, nil, 1, rootSigner(device, false)), device)
	r, err := nexttrust.CheckGenesis(rootRef, rootRaw, limit)
	if err != nil {
		t.Fatal(err)
	}
	scope := nextwire.ScopeID{1}
	person := nextwire.PersonID{2}
	gen := uint64(1)
	seed := bytes.Repeat([]byte{4}, 32)
	secret := bytes.Repeat([]byte{5}, 32)
	workspace := r.Workspace()
	info := append([]byte("enbu.data-key.v1"), workspace[:]...)
	info = append(info, scope[:]...)
	info = binary.BigEndian.AppendUint64(info, gen)
	scopeKey := fixtureKey(t, secret, info)
	roster, rosterID, membership := fixtureRoster(t, r, scope, device, person, gen, scopeKey, opt)
	grantBody, _, err := nextwire.EncodeGrantBody(&nextwire.Grant{Workspace: r.Workspace(), Scope: scope, Root: rootRef, Term: 1, Authority: device.id, Membership: &membership}, limit)
	if err != nil {
		t.Fatal(err)
	}
	grantRaw, grantRef := signed(t, nextwire.GrantStatement, grantBody, device)
	tree, treeID, pathID := fixtureTree(t, r, scope, device, person, gen, seed, secret, opt.wrongPaths)
	seats, seatsID := fixtureSeats(t, r, scope, device)
	empty := []nextwire.SnapshotCandidate{}
	snapshotPlain, err := nextwire.EncodeSnapshot(empty, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	snapshotKey := scopeKey
	if opt.wrongSnapshotKey {
		snapshotKey = bytes.Repeat([]byte{8}, 32)
	}
	snapshotPack, snapshotID := fixtureSealedPack(t, r, scope, nextwire.Snapshot, snapshotKey, snapshotPlain, 4)
	digest, err := nextwire.SuppliedSnapshotDigest(empty, scope, scopeKey, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	historyPack, historyID := fixtureSealedPack(t, r, scope, nextwire.HistoryIndex, scopeKey, fixtureEncode(t, []any{[]any{}}), 5)
	cp, err := nextwire.EncodeCoverageDelta(emptyCov(), replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	coveragePack, coverageID := fixtureSealedPack(t, r, scope, nextwire.Coverage, scopeKey, cp, 6)
	a := &nextwire.Anchor{Workspace: r.Workspace(), Scope: scope, Grant: grantRef, Snapshot: snapshotID, SnapshotDigest: digest, History: historyID, Coverage: coverageID, Keys: nextwire.KeysHead{Root: rootRef, Recovery: []nextwire.RecoverySeal{}, Roster: rosterID, Seats: seatsID, Tree: treeID, Paths: pathID, Generation: gen, Skips: []nextwire.RecordRef{}}}
	aBody, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	anchorRaw, anchorRef := signed(t, nextwire.AnchorStatement, aBody, device)
	controlObjects := append([][]byte{anchorRaw}, roster...)
	controlObjects = append(controlObjects, tree...)
	controlObjects = append(controlObjects, seats...)
	bundles := []nexttrust.CandidateFixtureBundle{{Role: nexttrust.CandidateFixtureRootRecord, Owner: rootRef, Objects: [][]byte{rootRaw}}, {Role: nexttrust.CandidateFixtureGrantRecord, Owner: grantRef, Objects: [][]byte{grantRaw, device.wire}}, {Role: nexttrust.CandidateFixtureAnchorControl, Owner: anchorRef, Objects: controlObjects}, {Role: nexttrust.CandidateFixtureSnapshotRoot, Owner: anchorRef, Objects: [][]byte{snapshotPack, historyPack}}, {Role: nexttrust.CandidateFixtureCoverageRoot, Owner: anchorRef, Objects: [][]byte{coveragePack}}}
	if opt.sequenceCuts > 0 {
		return fixtureSequenceScenario(t, &materialFixtureSetup{root: r, anchor: a, ref: anchorRef, bundles: bundles, device: device, pair: pair, key: scopeKey, options: opt})
	}
	if opt.material {
		return fixtureMaterialScenario(t, &materialFixtureSetup{root: r, anchor: a, ref: anchorRef, bundles: bundles, device: device, pair: pair, key: scopeKey, options: opt})
	}
	ca := nextwire.Creation{Anchor: anchorRef, Nonce: artifact.ID{1}}
	cb := nextwire.Creation{Anchor: anchorRef, Nonce: artifact.ID{2}}
	aid, bid := nextwire.CreatedArtifactID(ca), nextwire.CreatedArtifactID(cb)
	first, firstRef := fixtureWrite(t, r, scope, anchorRef, device, scopeKey, 7, nextwire.Edit{Artifact: aid, Create: &ca, Observed: []nextwire.VersionID{}, Value: replayValue("A")}, nextwire.Edit{Artifact: bid, Create: &cb, Observed: []nextwire.VersionID{}, Value: replayValue("B")})
	av, bv := nextwire.VersionID{Artifact: aid, Commit: firstRef.Statement}, nextwire.VersionID{Artifact: bid, Commit: firstRef.Statement}
	secondKey := scopeKey
	if opt.wrongChangesKey {
		secondKey = bytes.Repeat([]byte{9}, 32)
	}
	valueA := replayValue("A second")
	second, secondRef := fixtureWrite(t, r, scope, anchorRef, device, secondKey, 8, nextwire.Edit{Artifact: aid, Observed: []nextwire.VersionID{av}, Value: valueA}, nextwire.Edit{Artifact: bid, Observed: []nextwire.VersionID{bv}})
	valueB := replayValue("B concurrent")
	third, thirdRef := fixtureWrite(t, r, scope, anchorRef, device, scopeKey, 9, nextwire.Edit{Artifact: bid, Observed: []nextwire.VersionID{bv}, Value: valueB})
	pending, pendingRef := fixtureWrite(t, r, scope, anchorRef, device, scopeKey, 10, nextwire.Edit{Artifact: aid, Observed: []nextwire.VersionID{av}, Value: replayValue("not partial")}, nextwire.Edit{Artifact: bid, Observed: []nextwire.VersionID{{Artifact: bid, Commit: nextwire.StatementID{99}}}})
	bundles = append(bundles, second, third, pending, first) // deliberately reverse a causal dependency
	expected := []nextwire.SnapshotCandidate{{Version: nextwire.VersionID{Artifact: aid, Commit: secondRef.Statement}, Value: valueA, Author: device.id}, {Version: nextwire.VersionID{Artifact: bid, Commit: secondRef.Statement}, Author: device.id}, {Version: nextwire.VersionID{Artifact: bid, Commit: thirdRef.Statement}, Value: valueB, Author: device.id}}
	sort.Slice(expected, func(i, j int) bool {
		a, b := expected[i].Version, expected[j].Version
		if cmp := bytes.Compare(a.Artifact[:], b.Artifact[:]); cmp != 0 {
			return cmp < 0
		}
		return bytes.Compare(a.Commit[:], b.Commit[:]) < 0
	})
	resultDigest, err := nextwire.SuppliedSnapshotDigest(expected, scope, scopeKey, replayPayloadBudget)
	if err != nil {
		t.Fatal(err)
	}
	commitEnd := len(bundles)
	if opt.cut {
		covered := []nextwire.StatementID{firstRef.Statement, secondRef.Statement, thirdRef.Statement}
		bundles = append(bundles, fixtureCut(t, r, a, anchorRef, device, scopeKey, expected, covered, opt)...)
	}
	reader, loc, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 16, MaxObjects: 64, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	var cut *nexttrust.CandidateFixtureCut
	if opt.cut {
		cut = &nexttrust.CandidateFixtureCut{Anchor: loc[commitEnd], Snapshot: loc[commitEnd+1], Coverage: loc[commitEnd+2]}
	}
	return candidateBuilt{reader: reader, bundles: bundles, locators: loc, in: nexttrust.CandidateFixtureInput{Genesis: rootRef, Root: loc[0], Grant: loc[1], Anchor: loc[2], Snapshot: loc[3], Commits: loc[5:commitEnd], Cut: cut, Device: device.id, Identity: pair.Identity}, expected: expected, digest: resultDigest, pending: pendingRef.Statement}
}

func TestActualAuthenticatedCandidateFixtureReplay(t *testing.T) {
	t.Parallel()
	f := buildCandidateFixture(t, candidateOptions{})
	out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Live) != len(f.expected) || len(out.Applied) != 3 || len(out.Tombstones) != 1 || len(out.Pending) != 1 || out.Pending[0].Statement != f.pending || out.Pending[0].State != nexttrust.ReplayPendingDependencies || out.ViewDigest != f.digest {
		t.Fatalf("unexpected result: %+v", out)
	}
	for i, v := range out.Live {
		if v != f.expected[i].Version {
			t.Fatal(v, f.expected[i].Version)
		}
	}
	// Different fixture identity cannot satisfy the signed card recipient.
	other, err := age.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	f.in.Identity = other.Identity
	if out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget); out != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(out, err)
	}
}
func TestCandidateFixtureFailClosedActualDecryptAndRole(t *testing.T) {
	t.Parallel()
	for name, opt := range map[string]candidateOptions{"readonly": {readOnly: true}, "changes key": {wrongChangesKey: true}, "snapshot key": {wrongSnapshotKey: true}, "wrap AAD": {wrongWrapAAD: true}, "emergency membership": {wrongMembership: true}, "unexpected path page": {wrongPaths: true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := buildCandidateFixture(t, opt)
			out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &f.in, candidateBudget)
			if out != nil || err == nil {
				t.Fatal(out, err)
			}
			if opt.readOnly && !errors.Is(err, artifact.ErrAuthority) {
				t.Fatal(err)
			}
			if opt.wrongMembership && !errors.Is(err, nexttrust.ErrMembershipCommitment) {
				t.Fatal(err)
			}
		})
	}
}
func TestCandidateFixtureExactRootLocator(t *testing.T) {
	t.Parallel()
	f := buildCandidateFixture(t, candidateOptions{})
	in := f.in
	in.Snapshot = f.in.Anchor
	if out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), f.reader, &in, candidateBudget); out != nil || !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(out, err)
	}
	in = f.in
	wrong := in.Root
	wrong.Manifest[0] ^= 1
	if _, err := f.reader.Get(context.Background(), &wrong, in.Genesis.Object, limit); !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(err)
	}
	if _, err := f.reader.Get(context.Background(), &in.Anchor, in.Genesis.Object, limit); !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(err)
	}
}

func TestCandidateReaderImmutableRootLocalOwnership(t *testing.T) {
	t.Parallel()
	raw := []byte("public synthetic object")
	id := nextwire.ObjectID(sha256.Sum256(raw))
	shared := bytes.Clone(raw)
	roots := []nexttrust.CandidateFixtureBundle{
		{Role: nexttrust.CandidateFixtureCommitRoot, Owner: nextwire.RecordRef{Statement: nextwire.StatementID{1}}, Objects: [][]byte{raw}},
		{Role: nexttrust.CandidateFixtureCommitRoot, Owner: nextwire.RecordRef{Statement: nextwire.StatementID{2}}, Objects: [][]byte{shared}},
	}
	budget := nexttrust.CandidateFixtureReaderBudget{MaxRoots: 2, MaxObjects: 2, MaxBytes: 1024}
	reader, loc, err := nexttrust.BuildCandidateFixtureReader(roots, budget)
	if err != nil {
		t.Fatal(err)
	}
	raw[0] ^= 1
	shared[0] ^= 1
	for i := range loc {
		got, err := reader.Get(t.Context(), &loc[i], id, 1024)
		if err != nil || string(got) != "public synthetic object" {
			t.Fatal(got, err)
		}
		got[0] ^= 1
		reread, err := reader.Get(t.Context(), &loc[i], id, 1024)
		if err != nil || string(reread) != "public synthetic object" {
			t.Fatal(reread, err)
		}
	}
	wrong := loc[0]
	wrong.Root = loc[1].Root
	if _, err := reader.Get(t.Context(), &wrong, id, 1024); !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(err)
	}
	wrong = loc[0]
	wrong.Placement = nexttrust.CandidateFixtureControl
	if _, err := reader.Get(t.Context(), &wrong, id, 1024); !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
		t.Fatal(err)
	}
	if _, err := reader.Get(t.Context(), &loc[0], id, 1); !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := reader.Get(ctx, &loc[0], id, 1024); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	budget.MaxObjects = 1
	if r, _, err := nexttrust.BuildCandidateFixtureReader(roots, budget); r != nil || !errors.Is(err, nextwire.ErrPayloadBudget) {
		t.Fatal(r, err)
	}
}
