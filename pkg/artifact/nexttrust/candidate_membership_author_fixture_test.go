package nexttrust_test

import (
	"crypto/sha512"
	"net/http/httptest"
	"strings"
	"testing"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

type genericMembershipFixture struct {
	f          actualCutAuthorFixture
	registry   *fixturePublishingRegistry
	pub        *nextfixtureoci.LocalFixturePublisher
	host       string
	pb         *nextfixtureoci.LocalFixturePublicationBudget
	pin        *nextpinlocal.Store
	prior      *nexttrust.CandidatePinReceipt
	current    *nexttrust.CandidateFixtureCut
	bundles    map[nexttrust.CandidateFixtureLocator]nexttrust.CandidateFixtureBundle
	bindings   map[nexttrust.CandidateFixtureLocator]nexttrust.CandidateOCIRootBinding
	generation uint64
	dir        string
	fault      *issuanceFaultRegistry
	steps      []genericMembershipIssuedStep
	interrupt  bool
}
type genericMember struct {
	device   testDevice
	identity *agefile.HybridIdentity
	join     *nexttrust.CandidateJoinPlan
	approval nextwire.ApprovalID
}

func newGenericMembershipFixture(t *testing.T) *genericMembershipFixture {
	t.Helper()
	f := buildActualCutAuthor(t, true)
	r := newPublishingRegistry()
	fault := &issuanceFaultRegistry{r: r}
	srv := httptest.NewServer(fault)
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	pub, err := nextfixtureoci.NewLocalFixturePublisher(host, testControlRepo, testDataRepo)
	if err != nil {
		t.Fatal(err)
	}
	x := &genericMembershipFixture{f: f, registry: r, pub: pub, host: host, pb: publicationBudget(32, nextfixtureoci.ReuseUploadedBlobInOperation), bundles: make(map[nexttrust.CandidateFixtureLocator]nexttrust.CandidateFixtureBundle), bindings: make(map[nexttrust.CandidateFixtureLocator]nexttrust.CandidateOCIRootBinding), generation: 1, dir: t.TempDir(), fault: fault}
	_, locs, err := nexttrust.BuildCandidateFixtureReader(f.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 6, MaxObjects: 64, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	x.publish(t, f.bundles, locs)
	reader := x.localReader(t, locs)
	prior, err := nexttrust.VerifyCandidateGenesisPin(t.Context(), reader, &f.input.Initial, &f.input.InitialCoverage, f.budget.Fixture)
	if err != nil {
		t.Fatal(err)
	}
	pin, err := nextpinlocal.Open(x.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pin.Close() })
	if _, err = pin.Commit(t.Context(), prior, 0); err != nil {
		t.Fatal(err)
	}
	x.pin = pin
	x.prior = prior
	return x
}
func (x *genericMembershipFixture) publish(t *testing.T, bs []nexttrust.CandidateFixtureBundle, locs []nexttrust.CandidateFixtureLocator) {
	t.Helper()
	got, err := x.pub.Publish(t.Context(), bs, locs, x.pb)
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range locs {
		x.bundles[l] = bs[i]
		x.bindings[l] = got.Bindings[i]
	}
}
func (x *genericMembershipFixture) bindingList(t *testing.T, locs []nexttrust.CandidateFixtureLocator) []nexttrust.CandidateOCIRootBinding {
	t.Helper()
	bs := make([]nexttrust.CandidateOCIRootBinding, len(locs))
	for i, l := range locs {
		var ok bool
		bs[i], ok = x.bindings[l]
		if !ok {
			t.Fatal("missing exact test binding")
		}
	}
	return bs
}
func (x *genericMembershipFixture) localReader(t *testing.T, locs []nexttrust.CandidateFixtureLocator) *nexttrust.CandidateFixtureOCIReader {
	t.Helper()
	reader, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, x.bindingList(t, locs), x.pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	return reader
}
func (x *genericMembershipFixture) currentLocs() []nexttrust.CandidateFixtureLocator {
	i := &x.f.input.Initial
	locs := []nexttrust.CandidateFixtureLocator{i.Root, i.Grant, i.Anchor}
	if x.current == nil {
		return append(locs, i.Snapshot, x.f.input.InitialCoverage)
	}
	return append(locs, x.current.Anchor, x.current.Snapshot, x.current.Coverage)
}
func (x *genericMembershipFixture) newMember(t *testing.T, seed byte) *genericMember {
	t.Helper()
	ctx := t.Context()
	i := &x.f.input.Initial
	b := x.f.budget.Fixture
	root, err := x.f.source.Get(ctx, &i.Root, i.Genesis.Object, b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := x.f.source.Get(ctx, &i.Grant, i.Grant.Owner.Object, b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	card, err := x.f.source.Get(ctx, &i.Grant, nextwire.ObjectID(i.Device), b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	d, pair := fixtureDeviceSeed(t, seed)
	join, err := nextrepo.PrepareCandidateJoinRequest(ctx, &nexttrust.CandidateJoinAuthority{Genesis: i.Genesis, Grant: i.Grant.Owner, RootWire: root, GrantWire: grant, AuthorityCard: card}, d.signer, pair.PublicKey, "synthetic candidate member", b)
	if err != nil {
		t.Fatal(err)
	}
	x.publish(t, []nexttrust.CandidateFixtureBundle{join.Bundle}, []nexttrust.CandidateFixtureLocator{join.Locator})
	return &genericMember{device: d, identity: pair.Identity, join: join}
}
func (x *genericMembershipFixture) changeSource(t *testing.T, change *nexttrust.CandidateMembershipChange) (*nexttrust.CandidateFixtureReader, []nexttrust.CandidateOCIRootBinding) {
	t.Helper()
	locs := append(x.currentLocs(), change.Commits...)
	if change.Join != nil {
		locs = append(locs, change.Join.Join)
	}
	bs := make([]nexttrust.CandidateFixtureBundle, len(locs))
	for i, l := range locs {
		var ok bool
		bs[i], ok = x.bundles[l]
		if !ok {
			t.Fatal("missing exact test source")
		}
	}
	source, _, err := nexttrust.BuildCandidateFixtureReader(bs, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 8, MaxObjects: 160, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return source, x.bindingList(t, locs)
}
func (x *genericMembershipFixture) apply(t *testing.T, change *nexttrust.CandidateMembershipChange, expectedGeneration uint64) *nexttrust.CandidateMembershipAuthorPlan {
	t.Helper()
	ctx := t.Context()
	i := &x.f.input.Initial
	coverage := &x.f.input.InitialCoverage
	b := x.f.budget
	source, base := x.changeSource(t, change)
	plan, err := nextrepo.PrepareCandidateMembershipTransition(ctx, source, i, coverage, x.prior, change, x.f.device.signer, b)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Generation != expectedGeneration {
		t.Fatal(plan.Generation, expectedGeneration)
	}
	cut := &nexttrust.CandidateCutPlan{Cut: plan.Cut, Bundles: plan.Bundles}
	prepared, err := nexttrust.PrepareCandidateMembershipIssuance(ctx, source, i, coverage, x.prior, change, cut, b.Fixture, 32<<20)
	if err != nil {
		t.Fatal(err)
	}
	svc, err := nextissuancelocal.NewMembership(x.pin, x.host, testControlRepo, testDataRepo, base, *x.pb)
	if err != nil {
		t.Fatal(err)
	}
	c0 := x.registry.publicationCounts()
	m0, n0, _ := x.registry.counts()
	done := x.beginMembership(t, svc, prepared, base, change, cut)
	if done.Pin.LocalGeneration != x.generation+1 || done.Pin.Value.Anchor != plan.Cut.Anchor.Owner {
		t.Fatal(done.Pin)
	}
	pending, err := done.Receipt.MembershipRekeyPending()
	if err != nil || pending != plan.RekeyPending {
		t.Fatal(pending, err)
	}
	x.prior = done.Receipt
	x.generation = done.Pin.LocalGeneration
	x.current = &plan.Cut
	x.steps = append(x.steps, genericMembershipIssuedStep{change: *change, cut: plan.Cut})
	locs := []nexttrust.CandidateFixtureLocator{plan.Cut.Anchor, plan.Cut.Snapshot, plan.Cut.Coverage}
	for j, l := range locs {
		e, err := nexttrust.EncodeCandidateOCIFixtureRoot(&plan.Bundles[j], &l, x.pb.Roots)
		if err != nil {
			t.Fatal(err)
		}
		x.bundles[l] = plan.Bundles[j]
		x.bindings[l] = e.Binding
	}
	c1 := x.registry.publicationCounts()
	m1, n1, _ := x.registry.counts()
	t.Logf("generic authored membership seq %d gen %d: HEAD=%d POST=%d manifestPUT=%d GET manifest=%d blob=%d", done.Pin.Value.Sequence, plan.Generation, c1.heads-c0.heads, c1.posts-c0.posts, c1.manifestPuts-c0.manifestPuts, m1-m0, n1-n0)
	return plan
}
func (x *genericMembershipFixture) recipient(t *testing.T, m *genericMember, writer bool) {
	t.Helper()
	i := x.f.input.Initial
	i.Identity = nil
	reader := x.localReader(t, x.currentLocs())
	got, err := nexttrust.CheckCandidateMembershipRecipient(t.Context(), reader, &nexttrust.CandidateMembershipRecipientInput{Initial: i, Receipt: x.prior, Device: m.join.Device, Identity: m.identity, Version: x.f.creation.Version}, x.f.budget.Fixture)
	if err != nil || got.CanWrite != writer || got.Material == nil || got.Material.Digest != artifact.Digest(sha512.Sum384(x.f.data)) {
		t.Fatal(got, err)
	}
}
