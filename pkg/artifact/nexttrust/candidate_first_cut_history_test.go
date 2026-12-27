package nexttrust_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextrepo"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

func TestCandidateFirstCutRepeatedChunkAndSignedWrongHistory(t *testing.T) {
	t.Parallel()
	f := buildCandidateFixture(t, candidateOptions{material: true})
	seed := bytes.Repeat([]byte{1}, signing.SoftwareSeedSize)
	signer, err := signing.NewSoftwareSigner(seed)
	clear(seed)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = signer.Close() }()
	card, deviceID, err := nextwire.DecodeDeviceCard(f.bundles[1].Objects[1], limit)
	if err != nil || deviceID != f.in.Device || !signer.Public().Equal(card.Key) {
		t.Fatal(err)
	}
	d := testDevice{id: deviceID, card: card, wire: f.bundles[1].Objects[1], signer: signer}
	in := f.in
	in.Commits = nil
	in.Cut = nil
	in.MaterialReads = nil
	input := nexttrust.CandidateFirstCutInput{Initial: in, InitialCoverage: f.locators[4], Commit: f.locators[5]}
	b := materialBudgetForTest()
	b.MaxPackBytes = materialPackLimit
	plan, err := nextrepo.PrepareCandidateFirstCut(t.Context(), f.reader, &input, signer, nexttrust.CandidateFirstCutBudget{Fixture: b, MaxMaterialBytes: 16 << 20, MaxChunks: 3, MaxPlanBytes: 32 << 20})
	if err != nil || plan == nil {
		t.Fatal(err)
	}
	if len(plan.Bundles[1].Objects) != 5 {
		t.Fatal("repeated chunk should be owned once")
	}
	store, cut := buildFirstCutTestStore(t, f.bundles, plan.Bundles)
	got, err := nexttrust.CheckCandidateFirstCut(t.Context(), store, &input, cut, b)
	if err != nil || got == nil || got.Material.FetchedChunks != 3 || got.Material.VerifiedBytes != f.materialSize || got.Material.Digest != f.materialFull {
		t.Fatal(got, err)
	}
	testSignedWrongCutHistory(t, &f, &input, plan, d, b)
}
func buildFirstCutTestStore(t *testing.T, old, added []nexttrust.CandidateFixtureBundle) (*nexttrust.CandidateFixtureReader, *nexttrust.CandidateFixtureCut) {
	t.Helper()
	bundles := append(append([]nexttrust.CandidateFixtureBundle{}, old...), added...)
	store, locs, err := nexttrust.BuildCandidateFixtureReader(bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: len(bundles), MaxObjects: 128, MaxBytes: 64 << 20})
	if err != nil {
		t.Fatal(err)
	}
	i := len(old)
	return store, &nexttrust.CandidateFixtureCut{Anchor: locs[i], Snapshot: locs[i+1], Coverage: locs[i+2]}
}
func testSignedWrongCutHistory(t *testing.T, f *candidateBuilt, in *nexttrust.CandidateFirstCutInput, plan *nexttrust.CandidateFirstCutPlan, d testDevice, b nexttrust.CandidateFixtureBudget) {
	t.Helper()
	// This fixture deliberately uses the existing public synthetic test
	// key fixture, never real data. Re-sign a structurally valid cut
	// with the same authentic Snapshot/Coverage but false edit count.
	root, err := nexttrust.CheckGenesis(in.Initial.Genesis, f.bundles[0].Objects[0], limit)
	if err != nil {
		t.Fatal(err)
	}
	scope := nextwire.ScopeID{1}
	key := admissionDataKey(t, root, scope, 1, bytes.Repeat([]byte{5}, 32))
	defer clear(key)
	envelope, err := nextwire.DecodeTrustEnvelope(nextwire.AnchorStatement, plan.Bundles[0].Objects[0], limit)
	if err != nil {
		t.Fatal(err)
	}
	body, _, err := nextwire.DecodeAnchorBody(envelope.Body, limit)
	if err != nil {
		t.Fatal(err)
	}
	wrong := fixtureEncode(t, []any{in.Initial.Anchor.Owner, uint64(1), uint64(1), nil, nil, uint64(0), []any{[]any{in.Commit.Owner.Statement, d.id, nil, uint64(2), []any{[]any{f.materialVersion.Artifact, "set"}}}}})
	page, pageID := fixtureSealedPack(t, root, scope, nextwire.HistoryPage, key, wrong, 201)
	index, indexID := fixtureSealedPack(t, root, scope, nextwire.HistoryIndex, key, fixtureEncode(t, []any{[]nextwire.ObjectID{pageID}}), 202)
	body.History = indexID
	bodyWire, _, err := nextwire.EncodeAnchorBody(body, limit)
	if err != nil {
		t.Fatal(err)
	}
	wire, ref := signed(t, nextwire.AnchorStatement, bodyWire, d)
	added := append([]nexttrust.CandidateFixtureBundle{}, plan.Bundles...)
	for i := range added {
		added[i].Owner = ref
		added[i].Objects = append([][]byte{}, added[i].Objects...)
	}
	added[0].Objects[0] = wire
	added[1].Objects[1] = index
	added[1].Objects[2] = page
	store, cut := buildFirstCutTestStore(t, f.bundles, added)
	// The ordinary data replay still has exact signed Snapshot/Coverage.
	// History is a separate auditable display record and must reject.
	ordinary := in.Initial
	ordinary.Commits = []nexttrust.CandidateFixtureLocator{in.Commit}
	ordinary.Cut = cut
	if out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), store, &ordinary, b); out == nil || err != nil {
		t.Fatal("wrong history must not invalidate exact data projection", err)
	}
	if out, err := nexttrust.CheckCandidateFirstCut(t.Context(), store, in, cut, b); out != nil || !errors.Is(err, nexttrust.ErrCandidateHistoryMismatch) {
		t.Fatal(out, err)
	}
}
func TestCandidateFirstCutMissingOwnHistoryOrMaterial(t *testing.T) {
	t.Parallel()
	f := buildActualCutAuthor(t, true)
	plan, err := nextrepo.PrepareCandidateFirstCut(t.Context(), f.source, &f.input, f.device.signer, f.budget)
	if err != nil {
		t.Fatal(err)
	}
	for _, drop := range []int{2, 3} {
		added := append([]nexttrust.CandidateFixtureBundle{}, plan.Bundles...)
		objects := append([][]byte{}, added[1].Objects...)
		added[1].Objects = slices.Delete(objects, drop, drop+1)
		store, cut := buildFirstCutTestStore(t, f.bundles, added)
		if out, err := nexttrust.CheckCandidateFirstCut(t.Context(), store, &f.input, cut, f.budget.Fixture); out != nil || !errors.Is(err, nexttrust.ErrFixtureObjectMissing) {
			t.Fatal(out, err)
		}
	}
	store, cut := buildFirstCutTestStore(t, f.bundles, plan.Bundles)
	cut.Snapshot = f.input.Initial.Snapshot
	if out, err := nexttrust.CheckCandidateFirstCut(t.Context(), store, &f.input, cut, f.budget.Fixture); out != nil || !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(out, err)
	}
}

func TestCandidateFirstCutMatchingNonAuthorityReaderDenied(t *testing.T) {
	t.Parallel()
	s := handoverInitial(t)
	s.oldCut(t)
	source, locs, err := nexttrust.BuildCandidateFixtureReader(s.bundles, nexttrust.CandidateFixtureReaderBudget{MaxRoots: len(s.bundles), MaxObjects: 128, MaxBytes: 32 << 20})
	if err != nil {
		t.Fatal(err)
	}
	initial := nexttrust.CandidateFixtureInput{Genesis: s.rootRef, Root: locs[0], Grant: locs[1], Anchor: locs[2], Snapshot: locs[3], Device: s.newAuth.device.id, Identity: s.newAuth.pair.Identity}
	b := candidateBudget
	b.Material = nexttrust.CandidateFixtureMaterialBudget{MaxRequests: 1, MaxChunks: 1, MaxFetchedBytes: 1024, MaxPackBytes: materialPackLimit}
	read := initial
	read.Commits = []nexttrust.CandidateFixtureLocator{locs[5]}
	if out, err := nexttrust.RunCandidateFixtureReplay(t.Context(), source, &read, b); out == nil || err != nil {
		t.Fatal("actual existing reader could not replay", err)
	}
	input := nexttrust.CandidateFirstCutInput{Initial: initial, InitialCoverage: locs[4], Commit: locs[5]}
	if plan, err := nextrepo.PrepareCandidateFirstCut(t.Context(), source, &input, s.newAuth.device.signer, nexttrust.CandidateFirstCutBudget{Fixture: b, MaxMaterialBytes: 1024, MaxChunks: 1, MaxPlanBytes: limit}); plan != nil || !errors.Is(err, artifact.ErrAuthority) {
		t.Fatal(plan, err)
	}
}
