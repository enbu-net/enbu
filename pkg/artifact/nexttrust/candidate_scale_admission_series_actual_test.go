package nexttrust_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func TestCandidateActualSixtyAuthoredScaleAdmissions(t *testing.T) {
	t.Parallel()
	opt := multiFixtureOptions{count: 5, depth: 2}
	members := multiMembers(t, opt)
	f := buildMultiFixtureWithMembers(t, opt, members)
	owner := &members[0]
	initial := treeEditInitial(f, owner)
	b := candidateBudget
	b.Payload.MaxBytes = 1 << 20
	root, err := f.reader.Get(t.Context(), &initial.Root, initial.Genesis.Object, b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	grant, err := f.reader.Get(t.Context(), &initial.Grant, initial.Grant.Owner.Object, b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	card, err := f.reader.Get(t.Context(), &initial.Grant, nextwire.ObjectID(initial.Device), b.MaxRecordBytes)
	if err != nil {
		t.Fatal(err)
	}
	authority := &nexttrust.CandidateJoinAuthority{Genesis: initial.Genesis, Grant: initial.Grant.Owner, RootWire: root, GrantWire: grant, AuthorityCard: card}
	bundles := append([]nexttrust.CandidateFixtureBundle(nil), f.bundles...)
	locs := append([]nexttrust.CandidateFixtureLocator(nil), f.locators...)
	steps := make([]nexttrust.CandidateScaleStepForTest, 60)
	for i := range steps {
		d, p := fixtureDeviceSeed(t, byte(120+i))
		name := fmt.Sprintf("synthetic admitted %d", i)
		j, err := nextrepo.PrepareCandidateJoinRequest(t.Context(), authority, d.signer, p.PublicKey, name, b)
		if err != nil {
			t.Fatal(err)
		}
		steps[i] = nexttrust.CandidateScaleStepForTest{Approval: nexttrust.CandidateReaderApproval{Join: j.Locator, ExpectedDevice: j.Device, ExpectedNonce: j.Nonce, Name: name}, Slot: uint64(5 + i), Person: nextwire.PersonID{byte(10 + i)}, Identity: p.Identity}
		bundles = append(bundles, j.Bundle)
		locs = append(locs, j.Locator)
	}
	steps[0].Commits = f.in.Commits[:1]
	in := &nexttrust.CandidateScaleAdmissionForTestInput{Initial: initial, Coverage: f.locators[4]}
	pre, bindings := fixtureOCIRegistryFor(t, &candidateBuilt{bundles: bundles, locators: locs}, fixtureOCIOptions{})
	r := newPublishingRegistry()
	r.responses = pre.responses
	pub, host := useFixturePublisher(t, r)
	pb := publicationBudget(len(bundles)+3*len(steps), nextfixtureoci.ReuseUploadedBlobInOperation)
	base, err := nextfixtureoci.NewLocalReader(host, testControlRepo, testDataRepo, bindings, pb.Roots)
	if err != nil {
		t.Fatal(err)
	}
	state := &scaleSeriesPublication{t: t, pub: pub, host: host, budget: pb, bindings: bindings, routes: []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}}, owners: make(map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator)}
	for _, raw := range f.bundles[2].Objects {
		state.owners[nextwire.ObjectID(sha256.Sum256(raw))] = initial.Anchor
		if err := state.rememberContentHint(raw); err != nil {
			t.Fatal(err)
		}
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(base, state.routes, 0)
	if err != nil {
		t.Fatal(err)
	}
	out, err := nexttrust.CandidateRunActualScaleSeriesForTest(t.Context(), base, delta, in, steps, owner.device.signer, state.publish, nexttrust.CandidateFirstCutBudget{Fixture: b, MaxMaterialBytes: 8 << 20, MaxChunks: 2, MaxPlanBytes: 16 << 20})
	if err != nil || out == nil {
		t.Fatal("actual series", len(state.published), err)
	}
	if len(out.Steps) != 60 || len(state.published) != 60 {
		t.Fatal(out)
	}
	var hm, hb int
	hm += out.InitialManifests
	hb += out.InitialReads
	var minA, maxA, minV, maxV, minR, maxR int
	for i, s := range out.Steps {
		if s.Generation != uint64(i+2) || s.Live != 1 || s.History != 1 {
			t.Fatal(i, s)
		}
		hm += s.AuthorManifests + s.VerifyManifests + s.RecipientManifests
		hb += s.AuthorReads + s.VerifyReads + s.RecipientReads
		if i == 0 {
			minA, minV, minR = s.AuthorReads, s.VerifyReads, s.RecipientReads
		}
		minA, maxA = min(minA, s.AuthorReads), max(maxA, s.AuthorReads)
		minV, maxV = min(minV, s.VerifyReads), max(maxV, s.VerifyReads)
		minR, maxR = min(minR, s.RecipientReads), max(maxR, s.RecipientReads)
	}
	m, bg, other := r.counts()
	if m != hm || bg != hb || other != 0 {
		t.Fatal("HTTP/logical accounting", m, bg, other, hm, hb)
	}
	c := r.publicationCounts()
	t.Logf("actual authored 5→65 members: initial reads%d/manifests%d; author[%d,%d] authority verify[%d,%d] recipient[%d,%d] logical reads; total publish HEAD%d POST%d blobPUT%d manifestPUT%d; total GET manifests%d blobs%d; test-only explicit owner route entries%d; first=%+v last=%+v first publish=%+v last publish=%+v", out.InitialReads, out.InitialManifests, minA, maxA, minV, maxV, minR, maxR, c.heads, c.posts, c.blobPuts, c.manifestPuts, m, bg, state.routeCount, out.Steps[0], out.Steps[59], state.published[0], state.published[59])
	checkExactScaleReplay(t, base, state, r, in, steps, b)
}

type scaleSeriesPublication struct {
	t            *testing.T
	pub          *nextfixtureoci.LocalFixturePublisher
	host         string
	budget       *nextfixtureoci.LocalFixturePublicationBudget
	bindings     []nexttrust.CandidateOCIRootBinding
	routes       []nexttrust.CandidateDeltaControlBinding
	owners       map[nextwire.ObjectID]nexttrust.CandidateFixtureLocator
	routeCount   int
	published    []nextfixtureoci.LocalFixtureRootReceipt
	cuts         []nexttrust.CandidateFixtureCut
	approvals    []nextwire.ApprovalID
	finalDelta   *nexttrust.CandidateDeltaFixtureReader
	contentHints map[nextwire.ObjectID]nextwire.CandidateContentLocator
}

func (s *scaleSeriesPublication) publish(p *nexttrust.CandidateScaleAdmissionPlanForTest) (*nexttrust.CandidateDeltaFixtureReader, error) {
	// Include every prior exact ownership in this deliberately unoptimized
	// fixture mapping, but the new logical root may only access verified
	// prior ancestors. No manifest enumeration is used by the reader.
	retained := maps.Clone(s.owners)
	for _, raw := range p.Bundles[0].Objects {
		id := nextwire.ObjectID(sha256.Sum256(raw))
		delete(retained, id)
		s.owners[id] = p.Cut.Anchor
		if err := s.rememberContentHint(raw); err != nil {
			return nil, err
		}
	}
	s.routes = append(s.routes, nexttrust.CandidateDeltaControlBinding{Full: p.Cut.Anchor, Owned: p.Cut.Anchor, Retained: retained})
	s.routeCount += len(retained)
	r, err := s.pub.Publish(s.t.Context(), p.Bundles, []nexttrust.CandidateFixtureLocator{p.Cut.Anchor, p.Cut.Snapshot, p.Cut.Coverage}, s.budget)
	if err != nil {
		return nil, err
	}
	s.published = append(s.published, sumPublicationRoots(r.PerRoot))
	s.bindings = append(s.bindings, r.Bindings...)
	base, err := nextfixtureoci.NewLocalReader(s.host, testControlRepo, testDataRepo, s.bindings, s.budget.Roots)
	if err != nil {
		return nil, err
	}
	s.finalDelta, err = nexttrust.NewCandidateDeltaFixtureReader(base, s.routes, s.routeCount)
	if err == nil {
		s.cuts = append(s.cuts, p.Cut)
		s.approvals = append(s.approvals, p.Approval)
	}
	return s.finalDelta, err
}

func checkExactScaleReplay(t *testing.T, base *nexttrust.CandidateFixtureOCIReader, state *scaleSeriesPublication, r *fixturePublishingRegistry, in *nexttrust.CandidateScaleAdmissionForTestInput, steps []nexttrust.CandidateScaleStepForTest, b nexttrust.CandidateFixtureBudget) {
	t.Helper()
	m0, b0, o0 := r.counts()
	cold, err := nexttrust.CandidateReplayActualScaleForTest(t.Context(), base, state.finalDelta, in, steps, state.cuts, false, b)
	if err != nil {
		t.Fatal(err)
	}
	m1, b1, o1 := r.counts()
	warm, err := nexttrust.CandidateReplayActualScaleForTest(t.Context(), base, state.finalDelta, in, steps, state.cuts, true, b)
	if err != nil {
		t.Fatal(err)
	}
	m2, b2, o2 := r.counts()
	if o0 != o1 || o1 != o2 || m1-m0 != cold.InitialManifests+cold.AuthorityManifests || m2-m1 != warm.InitialManifests+warm.AuthorityManifests || b1-b0 != cold.InitialReads+cold.AuthorityReads || b2-b1 != warm.InitialReads+warm.AuthorityReads || b1-b0 != b2-b1 || cold.Final != warm.Final || cold.Live != warm.Live || cold.History != warm.History || cold.AuthorityManifests <= warm.AuthorityManifests {
		t.Fatal(cold, warm, m0, m1, m2, b0, b1, b2)
	}
	t.Logf("exact 60 authority replay cold manifest GET %d→warm %d; blob GET unchanged %d; per admission manifests first/last %d/%d→%d/%d range %d–%d→%d–%d; retained prior root metadata %d roots/%d descriptors; final identical live%d history%d", m1-m0, m2-m1, b1-b0, cold.FirstManifests, cold.LastManifests, warm.FirstManifests, warm.LastManifests, cold.MinManifests, cold.MaxManifests, warm.MinManifests, warm.MaxManifests, warm.CacheRoots, warm.CacheObjects, warm.Live, warm.History)
	reopened, err := nexttrust.CandidateReopenScaleReplayForTest(t.Context(), state.finalDelta, in, cold, steps[len(steps)-1].Approval.ExpectedDevice, b)
	if err != nil || reopened.Final != cold.Final || reopened.Live != cold.Live || reopened.History != cold.History || reopened.CompleteRosterPages != 0 || reopened.Reads > 20 {
		t.Fatal(reopened, err)
	}
	m3, b3, o3 := r.counts()
	if o3 != o2 || m3-m2 != reopened.Manifests || b3-b2 != reopened.Reads {
		t.Fatal("receipt separate HTTP accounting", m3, b3, o3, reopened)
	}
	t.Logf("actual sixty-admission current receipt reopen %d object/%d manifest GET, complete roster pages%d, exact same final live%d history%d", reopened.Reads, reopened.Manifests, reopened.CompleteRosterPages, reopened.Live, reopened.History)

	direct, err := nexttrust.CandidateReplayScaleWithDirectHintsForTest(t.Context(), base, state.finalDelta, in, steps, state.cuts, state.contentHints, b)
	if err != nil || direct.Final != cold.Final || direct.Live != cold.Live || direct.History != cold.History || direct.AuthorityReads != cold.AuthorityReads || direct.DirectRetainedReads == 0 || direct.AuthorityManifests >= cold.AuthorityManifests {
		t.Fatal(direct, err)
	}
	m4, b4, o4 := r.counts()
	if o4 != o3 || m4-m3 != direct.InitialManifests+direct.AuthorityManifests || b4-b3 != direct.InitialReads+direct.AuthorityReads {
		t.Fatal("direct exact request accounting", m4, b4, o4, direct)
	}
	t.Logf("same tape direct retained selected transport: %d→%d total fresh authority manifest GET, %d blob GET unchanged, %d retained direct reads; per admission manifests %d–%d→%d–%d, explicit untrusted %d size hints; no old manifest ownership/liveness proof", m1-m0, m4-m3, b4-b3, direct.DirectRetainedReads, cold.MinManifests, cold.MaxManifests, direct.MinManifests, direct.MaxManifests, len(state.contentHints))

	if absent, err := nexttrust.CandidateReplayScaleWithDirectHintsForTest(t.Context(), base, state.finalDelta, in, steps, state.cuts, nil, b); absent != nil || !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal("missing exact direct hint must not fallback", absent, err)
	}
}

func (s *scaleSeriesPublication) rememberContentHint(raw []byte) error {
	if s.contentHints == nil {
		s.contentHints = make(map[nextwire.ObjectID]nextwire.CandidateContentLocator)
	}
	ref, err := nextwire.MakeCandidateContentLocator(raw, 8<<20)
	if err != nil {
		return err
	}
	s.contentHints[ref.Object] = ref
	return nil
}
