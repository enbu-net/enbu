package nexttrust_test

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func checkDenseIntegratedAdmission(t *testing.T, f candidateBuilt, members []fixtureMember, b nexttrust.CandidateFixtureBudget) {
	t.Helper()
	checkIntegratedAdmissionAt(t, f, members, b, 1000, 6, 2, 0)
}
func checkIntegratedAdmissionAt(t *testing.T, f candidateBuilt, members []fixtureMember, b nexttrust.CandidateFixtureBudget, slot uint64, treeObjects, rosterChanged, positionalPacks int) {
	t.Helper()
	ctx := t.Context()
	positional := positionalPacks > 0
	owner := &members[0]
	initial := treeEditInitial(f, owner)
	if positional {
		initial.PathMode = nexttrust.CandidateFixturePositionalIndexedPath
	}
	root, err := f.reader.Get(ctx, &initial.Root, initial.Genesis.Object, b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := f.reader.Get(ctx, &initial.Grant, initial.Grant.Owner.Object, b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	card, err := f.reader.Get(ctx, &initial.Grant, nextwire.ObjectID(initial.Device), b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	member := treeEditNewMember(t, slot)
	join, err := nextrepo.PrepareCandidateJoinRequest(ctx, &nexttrust.CandidateJoinAuthority{Genesis: initial.Genesis, Grant: initial.Grant.Owner, RootWire: root, GrantWire: grant, AuthorityCard: card}, member.device.signer, member.pair.PublicKey, "synthetic integrated member", b)
	if err != nil {
		t.Fatal(err)
	}
	bundles := append(append([]nexttrust.CandidateFixtureBundle(nil), f.bundles...), join.Bundle)
	source, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 16, MaxObjects: 10000, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	in := &nexttrust.CandidateScaleAdmissionForTestInput{Initial: initial, Coverage: f.locators[4], Approval: nexttrust.CandidateReaderApproval{Join: join.Locator, ExpectedDevice: join.Device, ExpectedNonce: join.Nonce, Name: "synthetic integrated member"}, Slot: slot, Person: nextwire.PersonID{}, Commits: f.in.Commits[:1]}
	plan, err := nexttrust.CandidateAuthorScaleAdmissionForTest(ctx, source, in, owner.device.signer, nexttrust.CandidateFirstCutBudget{Fixture: b, MaxMaterialBytes: 8 << 20, MaxChunks: 2, MaxPlanBytes: 16 << 20})
	if err != nil || plan == nil {
		t.Fatal("author", err)
	}
	if plan.Generation != 2 || plan.Participant != join.Device || plan.TreeIntroduced != treeObjects || plan.RosterChanged != rosterChanged {
		t.Fatal("unexpected author result", plan.Generation, plan.Participant, plan.TreeIntroduced, plan.RosterChanged)
	}
	pre, bindings := fixtureOCIRegistryFor(t, &candidateBuilt{bundles: bundles, locators: locs}, fixtureOCIOptions{})
	r := newPublishingRegistry()
	r.responses = pre.responses
	pub, host := useFixturePublisher(t, r)
	pb := publicationBudget(16, nextfixtureoci.ReuseUploadedBlobInOperation)
	receipt, err := pub.Publish(ctx, plan.Bundles, []nexttrust.CandidateFixtureLocator{plan.Cut.Anchor, plan.Cut.Snapshot, plan.Cut.Coverage}, pb)
	if err != nil || receipt == nil {
		t.Fatal(err)
	}
	bindings = append(bindings, receipt.Bindings...)
	base, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bindings, pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	old := initial.Anchor
	routes := make(map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator)
	for _, raw := range f.bundles[2].Objects {
		routes[nextwire.ObjectID(sha256.Sum256(raw))] = old
	}
	for _, raw := range plan.Bundles[0].Objects {
		delete(routes, nextwire.ObjectID(sha256.Sum256(raw)))
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(base, []nexttrust.CandidateDeltaControlBinding{{Full: old, Owned: old}, {Full: plan.Cut.Anchor, Owned: plan.Cut.Anchor, Retained: routes}}, len(routes))
	if err != nil {
		t.Fatal(err)
	}
	result, err := nexttrust.CandidateCheckScaleAdmissionForTest(ctx, base, delta, in, &plan.Cut, member.pair.Identity, treeEditRecipient(&members[len(members)-1]), b)
	if err != nil || result.Live != 1 || result.History != 1 {
		t.Fatal(result, err)
	}
	pathPacks := 0
	for _, raw := range plan.Bundles[0].Objects {
		if !slices.Contains(result.CheckedControlIDs, nextwire.ObjectID(sha256.Sum256(raw))) {
			t.Fatal("new control object not verified")
		}
		if pack, _, err := nextwire.DecodePack(raw, b.MaxPackBytes); err == nil && (pack.Content == nextwire.PathPage || pack.Content == nextwire.PathIndex) {
			pathPacks++
		}
	}
	if positional && pathPacks != positionalPacks {
		t.Fatal("unexpected changed positional packs", pathPacks, positionalPacks)
	}
	c := r.publicationCounts()
	m, bg, other := r.counts()
	if other != 0 || m != result.InitialManifests+result.VerifyManifests+result.RecipientManifests+result.ContinuingManifests {
		t.Fatal(m, bg, other, result)
	}
	t.Logf("actual signed %d→%d admission positional=%v (preseed old roots, local synthetic HTTP): initial author reads%d; author reads%d tree%d; new control objects%d; publish HEAD%d POST%d blobPUT%d manifestPUT%d; independent readback initial%d/%d manifests authority%d/%d manifests separate recipient%d/%d manifests continuing%d/%d manifests total HTTP GET%d/%d; exact live%d history%d", len(members), len(members)+1, positional, plan.InitialReads, plan.AuthorReads, plan.TreeReads, len(plan.Bundles[0].Objects), c.heads, c.posts, c.blobPuts, c.manifestPuts, result.InitialReads, result.InitialManifests, result.VerifyReads, result.VerifyManifests, result.RecipientReads, result.RecipientManifests, result.ContinuingReads, result.ContinuingManifests, m, bg, result.Live, result.History)
	// The actual existing member identity is not the admitted identity.
	if v, err := nexttrust.CandidateCheckScaleAdmissionForTest(ctx, base, delta, in, &plan.Cut, owner.pair.Identity, treeEditRecipient(&members[len(members)-1]), b); v != nil || err == nil {
		t.Fatal("wrong recipient accepted")
	}
	wrong := *in
	wrong.Slot = slot + 1
	if v, err := nexttrust.CandidateCheckScaleAdmissionForTest(ctx, base, delta, &wrong, &plan.Cut, member.pair.Identity, treeEditRecipient(&members[len(members)-1]), b); v != nil || err == nil {
		t.Fatal("wrong explicit leaf accepted")
	}
	wrong = *in
	wrong.Approval.ExpectedNonce[0] ^= 1
	if v, err := nexttrust.CandidateCheckScaleAdmissionForTest(ctx, base, delta, &wrong, &plan.Cut, member.pair.Identity, treeEditRecipient(&members[len(members)-1]), b); v != nil || err == nil {
		t.Fatal("wrong explicit join nonce accepted")
	}
	missing, err := nexttrust.NewCandidateDeltaFixtureReader(base, []nexttrust.CandidateDeltaControlBinding{{Full: old, Owned: old}, {Full: plan.Cut.Anchor, Owned: plan.Cut.Anchor}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := nexttrust.CandidateCheckScaleAdmissionForTest(ctx, base, missing, in, &plan.Cut, member.pair.Identity, treeEditRecipient(&members[len(members)-1]), b); v != nil || err == nil {
		t.Fatal("missing prior owner routes accepted", v, err)
	}
}

func TestCandidateActualSamePersonAdmission(t *testing.T) {
	t.Parallel()
	opt := multiFixtureOptions{count: 5, depth: 2}
	members := multiMembers(t, opt)
	f := buildMultiFixtureWithMembers(t, opt, members)
	checkActualSamePersonAdmission(t, f, members, &members[1], nextwire.ApprovalID{1}, nil, 3, candidateBudget)
}

func checkActualSamePersonAdmission(t *testing.T, f candidateBuilt, members []fixtureMember, existing *fixtureMember, approval nextwire.ApprovalID, more []nexttrust.CandidateTreeEditRecipientForTest, expectedTree int, b nexttrust.CandidateFixtureBudget) {
	t.Helper()
	ctx := t.Context()
	owner := &members[0]
	initial := treeEditInitial(f, owner)
	root, err := f.reader.Get(ctx, &initial.Root, initial.Genesis.Object, b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := f.reader.Get(ctx, &initial.Grant, initial.Grant.Owner.Object, b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	card, err := f.reader.Get(ctx, &initial.Grant, nextwire.ObjectID(initial.Device), b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	member := treeEditNewMember(t, existing.slot)
	join, err := nextrepo.PrepareCandidateJoinRequest(ctx, &nexttrust.CandidateJoinAuthority{Genesis: initial.Genesis, Grant: initial.Grant.Owner, RootWire: root, GrantWire: grant, AuthorityCard: card}, member.device.signer, member.pair.PublicKey, "synthetic integrated member", b)
	if err != nil {
		t.Fatal(err)
	}
	bundles := append(append([]nexttrust.CandidateFixtureBundle(nil), f.bundles...), join.Bundle)
	source, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: 16, MaxObjects: 10000, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	in := &nexttrust.CandidateScaleAdmissionForTestInput{Initial: initial, Coverage: f.locators[4], Approval: nexttrust.CandidateReaderApproval{Join: join.Locator, ExpectedDevice: join.Device, ExpectedNonce: join.Nonce, Name: "synthetic integrated member"}, Slot: existing.slot, Person: existing.person, ExistingDevice: &existing.device.id, ExistingApproval: approval, AdditionalContinuing: more, Commits: f.in.Commits[:1]}
	plan, err := nexttrust.CandidateAuthorScaleAdmissionForTest(ctx, source, in, owner.device.signer, nexttrust.CandidateFirstCutBudget{Fixture: b, MaxMaterialBytes: 8 << 20, MaxChunks: 2, MaxPlanBytes: 16 << 20})
	if err != nil || plan.Generation != 2 || plan.Participant != join.Device || plan.TreeIntroduced != expectedTree || plan.RosterChanged != 1 {
		t.Fatal(plan, err)
	}
	pre, bindings := fixtureOCIRegistryFor(t, &candidateBuilt{bundles: bundles, locators: locs}, fixtureOCIOptions{})
	r := newPublishingRegistry()
	r.responses = pre.responses
	pub, host := useFixturePublisher(t, r)
	pb := publicationBudget(16, nextfixtureoci.ReuseUploadedBlobInOperation)
	if len(f.bundles[2].Objects) > 4096 {
		// Separately declared local fixture capacity; prior budget
		// rejection is asserted in the 3000-device read test.
		pb.Roots.MaxObjectsPerRoot = 8192
	}
	receipt, err := pub.Publish(ctx, plan.Bundles, []nexttrust.CandidateFixtureLocator{plan.Cut.Anchor, plan.Cut.Snapshot, plan.Cut.Coverage}, pb)
	if err != nil || receipt == nil {
		t.Fatal(err)
	}
	bindings = append(bindings, receipt.Bindings...)
	base, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bindings, pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	old := initial.Anchor
	routes := make(map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator)
	for _, raw := range f.bundles[2].Objects {
		routes[nextwire.ObjectID(sha256.Sum256(raw))] = old
	}
	for _, raw := range plan.Bundles[0].Objects {
		delete(routes, nextwire.ObjectID(sha256.Sum256(raw)))
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(base, []nexttrust.CandidateDeltaControlBinding{{Full: old, Owned: old}, {Full: plan.Cut.Anchor, Owned: plan.Cut.Anchor, Retained: routes}}, len(routes))
	if err != nil {
		t.Fatal(err)
	}
	result, err := nexttrust.CandidateCheckScaleAdmissionForTest(ctx, base, delta, in, &plan.Cut, member.pair.Identity, treeEditRecipient(existing), b)
	if err != nil || result.Live != 1 || result.History != 1 {
		t.Fatal(result, err)
	}
	for _, raw := range plan.Bundles[0].Objects {
		if !slices.Contains(result.CheckedControlIDs, nextwire.ObjectID(sha256.Sum256(raw))) {
			t.Fatal("new control object not verified")
		}
	}
	c := r.publicationCounts()
	m, bg, other := r.counts()
	if other != 0 || m != result.InitialManifests+result.VerifyManifests+result.RecipientManifests+result.ContinuingManifests {
		t.Fatal(m, bg, other, result)
	}
	t.Logf("actual signed same-person device admission (preseed old roots, local synthetic HTTP): initial author reads%d; author reads%d tree%d; new control objects%d; publish HEAD%d POST%d blobPUT%d manifestPUT%d; independent readback initial%d/%d manifests authority%d/%d manifests separate recipient%d/%d manifests continuing%d/%d manifests total HTTP GET%d/%d; exact live%d history%d", plan.InitialReads, plan.AuthorReads, plan.TreeReads, len(plan.Bundles[0].Objects), c.heads, c.posts, c.blobPuts, c.manifestPuts, result.InitialReads, result.InitialManifests, result.VerifyReads, result.VerifyManifests, result.RecipientReads, result.RecipientManifests, result.ContinuingReads, result.ContinuingManifests, m, bg, result.Live, result.History)
	// The actual existing member identity is not the admitted identity.
	if v, err := nexttrust.CandidateCheckScaleAdmissionForTest(ctx, base, delta, in, &plan.Cut, owner.pair.Identity, treeEditRecipient(existing), b); v != nil || err == nil {
		t.Fatal("wrong recipient accepted")
	}
	wrong := *in
	wrong.Slot = ^uint64(0)
	if v, err := nexttrust.CandidateCheckScaleAdmissionForTest(ctx, base, delta, &wrong, &plan.Cut, member.pair.Identity, treeEditRecipient(existing), b); v != nil || err == nil {
		t.Fatal("wrong explicit leaf accepted")
	}
	wrong = *in
	wrong.Person = members[2].person
	if v, err := nexttrust.CandidateCheckScaleAdmissionForTest(ctx, base, delta, &wrong, &plan.Cut, member.pair.Identity, treeEditRecipient(existing), b); v != nil || err == nil {
		t.Fatal("wrong explicitly selected existing person accepted")
	}
	wrong = *in
	wrong.ExistingApproval[0] ^= 1
	if v, err := nexttrust.CandidateCheckScaleAdmissionForTest(ctx, base, delta, &wrong, &plan.Cut, member.pair.Identity, treeEditRecipient(existing), b); v != nil || err == nil {
		t.Fatal("wrong existing approval accepted")
	}
	wrong = *in
	wrong.Approval.ExpectedNonce[0] ^= 1
	if v, err := nexttrust.CandidateCheckScaleAdmissionForTest(ctx, base, delta, &wrong, &plan.Cut, member.pair.Identity, treeEditRecipient(existing), b); v != nil || err == nil {
		t.Fatal("wrong explicit join nonce accepted")
	}
	missing, err := nexttrust.NewCandidateDeltaFixtureReader(base, []nexttrust.CandidateDeltaControlBinding{{Full: old, Owned: old}, {Full: plan.Cut.Anchor, Owned: plan.Cut.Anchor}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if v, err := nexttrust.CandidateCheckScaleAdmissionForTest(ctx, base, missing, in, &plan.Cut, member.pair.Identity, treeEditRecipient(existing), b); v != nil || err == nil {
		t.Fatal("missing prior owner routes accepted", v, err)
	}
}

func TestCandidatePositionalActualScaleAuthor1000AndPageBoundary(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		count        int
		depth        uint64
		tree, roster int
	}{{64, 4, 5, 1}, {1000, 5, 6, 2}} {
		t.Run(fmt.Sprint(c.count), func(t *testing.T) {
			t.Parallel()
			opt := multiFixtureOptions{depth: c.depth, count: c.count, positional: true}
			members := multiMembers(t, opt)
			f := buildMultiFixtureWithMembers(t, opt, members)
			b := candidateBudget
			b.Payload.MaxBytes = 1 << 20
			checkIntegratedAdmissionAt(t, f, members, b, uint64(c.count), c.tree, c.roster, 2)
		})
	}
}

func TestCandidatePositionalActualGrowth(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		count         int
		depth         uint64
		roster, packs int
	}{{4, 1, 1, 2}, {16, 2, 1, 2}, {64, 3, 1, 3}, {256, 4, 2, 2}} {
		t.Run(fmt.Sprint(c.count), func(t *testing.T) {
			t.Parallel()
			opt := multiFixtureOptions{depth: c.depth, count: c.count, positional: true}
			members := multiMembers(t, opt)
			f := buildMultiFixtureWithMembers(t, opt, members)
			b := candidateBudget
			b.Payload.MaxBytes = 1 << 20
			checkIntegratedAdmissionAt(t, f, members, b, uint64(c.count), int(c.depth)+3, c.roster, c.packs)
		})
	}
}
