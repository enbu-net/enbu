package nexttrust_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"testing"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
)

func TestCandidatePinnedCheckpointReadsCurrentBlobAfterOldDataGC(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	x := buildActualScaleOutboxMaterialFixture(t, true)
	plan, retained, prepared := x.prepare(t)
	alternate, _, _ := x.prepare(t)
	if alternate.Cut.Anchor.Owner.Statement == plan.Cut.Anchor.Owner.Statement {
		t.Fatal("expected separately signed alternate successor fixture")
	}
	store, err := nextpinlocal.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	if _, err = store.Commit(ctx, x.genesis, 0); err != nil {
		t.Fatal(err)
	}
	initial := &x.f.input.Initial
	routes := []nexttrust.CandidateDeltaControlBinding{{Full: initial.Anchor, Owned: initial.Anchor}}
	svc, err := nextissuancelocal.NewMembership(store, x.host, testControlRepo, testDataRepo, x.bindings, *x.budget)
	if err != nil {
		t.Fatal(err)
	}
	req := &nextissuancelocal.ScaleAdmissionContext{Initial: initial, Prior: x.authority, Admission: x.input, PriorRoutes: routes, Retained: retained, MaxRoutes: len(retained)}
	issued, err := svc.BeginScaleAdmission(ctx, prepared, req, x.f.budget.Fixture, 1)
	if err != nil {
		t.Fatal(err)
	}
	current, err := issued.Receipt.ScaleAuthority()
	if err != nil {
		t.Fatal(err)
	}
	if err = nexttrust.CandidateCheckPinnedWitnessUnknownBaselineForTest(current); err != nil {
		t.Fatal("unknown/revoked own baseline accepted", err)
	}
	// Actual new immutable control, Snapshot and Coverage descriptor bindings.
	bindings := slices.Clone(x.bindings)
	locs := []nexttrust.CandidateFixtureLocator{plan.Cut.Anchor, plan.Cut.Snapshot, plan.Cut.Coverage}
	for i := range plan.Bundles {
		encoded, e := nexttrust.EncodeCandidateOCIFixtureRoot(&plan.Bundles[i], &locs[i], x.budget.Roots)
		if e != nil {
			t.Fatal(e)
		}
		bindings = append(bindings, encoded.Binding)
	}
	// Allow future authoring headroom in the local fixture Service
	// constructor; no actual new publication is attempted here.
	budget := *x.budget
	budget.Roots.MaxRoots += 3
	newSvc, err := nextissuancelocal.NewMembership(store, x.host, testControlRepo, testDataRepo, bindings, budget)
	if err != nil {
		t.Fatal(err)
	}
	routes = append(routes, nexttrust.CandidateDeltaControlBinding{Full: plan.Cut.Anchor, Owned: plan.Cut.Anchor, Retained: retained})
	access := &nextissuancelocal.ScaleWorkspaceAccess{Initial: initial, Prior: current, PriorRoutes: routes, MaxRoutes: len(retained)}
	identity := func(context.Context) (*agefile.HybridIdentity, error) { return initial.Identity, nil }
	session, err := nextissuancelocal.NewScaleStatusSession(newSvc, access, x.f.budget.Fixture, identity)
	if err != nil {
		t.Fatal(err)
	}
	beforeWrites := x.r.publicationCounts()
	want := nextwire.Digest(sha256.Sum256(x.f.data))
	check := func() {
		t.Helper()
		out, e := session.PinnedCheckpoint(ctx, &x.f.creation.Version)
		if e != nil || out.Pin != issued.Pin.Value || !out.CanRead || !out.CanWrite || out.KeyGeneration != 2 || len(out.Live) != 1 || out.IndexedHistoryPages != 1 || out.Material == nil || out.Material.Digest != want || out.Material.VerifiedBytes != uint64(len(x.f.data)) || out.Material.FetchedChunks != 2 {
			t.Fatal(out, e)
		}
	}
	check()
	// The original answered Join, covered Commit, previous Snapshot and
	// old Coverage roots are intentionally inaccessible. Required admin
	// and current Snapshot/chunk bindings remain.
	removed := 0
	x.r.mu.Lock()
	for _, binding := range x.bindings {
		loc := binding.Locator
		switch loc.Role {
		case nexttrust.CandidateFixtureJoinRequest, nexttrust.CandidateFixtureCommitRoot, nexttrust.CandidateFixtureSnapshotRoot, nexttrust.CandidateFixtureCoverageRoot:
			path := "/v2/" + fixtureOCIRepository(&loc) + "/manifests/sha256:" + hex.EncodeToString(binding.Manifest[:])
			if _, ok := x.r.responses[path]; ok {
				delete(x.r.responses, path)
				removed++
			}

		case nexttrust.CandidateFixtureRootRecord, nexttrust.CandidateFixtureGrantRecord, nexttrust.CandidateFixtureAnchorControl, nexttrust.CandidateFixtureCoverageCarry:
			// Keep administrative and carry roots in this fixture.
		}
	}
	x.r.mu.Unlock()
	if removed != 4 {
		t.Fatal("expected old data and answered Join roots absent", removed)
	}
	m0, b0, o0 := x.r.counts()
	check()
	m1, b1, o1 := x.r.counts()
	if o1 != o0 || x.r.publicationCounts() != beforeWrites {
		t.Fatal("checkpoint view wrote")
	}
	t.Logf("post-GC exact pinned blob reopened %d manifest/%d blob GETs, two actual chunks, old Join/Commit/Snapshot/Coverage roots absent", m1-m0, b1-b0)
	// Wrong identity and stale/forked expected pin cannot acquire a view.
	_, wrong := fixtureDeviceSeed(t, 203)
	unauthorized, err := nextissuancelocal.NewScaleStatusSession(newSvc, access, x.f.budget.Fixture, func(context.Context) (*agefile.HybridIdentity, error) { return wrong.Identity, nil })
	if err != nil {
		t.Fatal(err)
	}
	if out, e := unauthorized.PinnedCheckpoint(ctx, nil); out != nil || e == nil {
		t.Fatal("wrong identity accepted", e)
	}
	base, err := nextfixtureoci.NewLocalReader(x.host, testControlRepo, testDataRepo, bindings, budget.Roots)
	if err != nil {
		t.Fatal(err)
	}
	delta, err := nexttrust.NewCandidateDeltaFixtureReader(base, routes, len(retained))
	if err != nil {
		t.Fatal(err)
	}
	witness, err := nexttrust.NewCandidatePinnedCheckpointWitness(current)
	if err != nil {
		t.Fatal(err)
	}
	in := &nexttrust.CandidatePinnedCheckpointAccess{Genesis: initial.Genesis, Root: initial.Root, Grant: initial.Grant, Device: initial.Device, Identity: initial.Identity}
	badAccess := *in
	badAccess.Grant = badAccess.Root
	if out, e := nexttrust.ReadCandidatePinnedCheckpoint(ctx, delta, &badAccess, &issued.Pin.Value, witness, nil, x.f.budget.Fixture); out != nil || e == nil {
		t.Fatal("wrong Grant accepted", e)
	}
	wrongPin := issued.Pin.Value
	wrongPin.Anchor = alternate.Cut.Anchor.Owner
	if out, e := nexttrust.ReadCandidatePinnedCheckpoint(ctx, delta, in, &wrongPin, witness, nil, x.f.budget.Fixture); out != nil || e == nil {
		t.Fatal("alternate same-position signed Anchor accepted", e)
	}
	wrongPin = issued.Pin.Value
	wrongPin.Sequence = 0
	if out, e := nexttrust.ReadCandidatePinnedCheckpoint(ctx, delta, in, &wrongPin, witness, nil, x.f.budget.Fixture); out != nil || e == nil {
		t.Fatal("stale pin accepted", e)
	}
	if out, e := nexttrust.ReadCandidatePinnedCheckpoint(ctx, delta, in, &issued.Pin.Value, &nexttrust.CandidatePinnedCheckpointWitness{}, nil, x.f.budget.Fixture); out != nil || e == nil {
		t.Fatal("raw zero witness accepted", e)
	}
	// Remove one exact currently required chunk, not an obsolete root.
	chunkPath := "/v2/" + testDataRepo + "/blobs/" + digest.FromBytes(x.f.creation.Bundle.Objects[2]).String()
	x.r.mu.Lock()
	savedChunk, ok := x.r.responses[chunkPath]
	delete(x.r.responses, chunkPath)
	x.r.mu.Unlock()
	if !ok {
		t.Fatal("current chunk absent before test")
	}
	if out, e := session.PinnedCheckpoint(ctx, &x.f.creation.Version); out != nil || e == nil {
		t.Fatal("missing current chunk accepted", e)
	}
	x.r.mu.Lock()
	x.r.responses[chunkPath] = savedChunk
	x.r.mu.Unlock()
	var snapPath string
	for _, binding := range bindings {
		if binding.Locator == plan.Cut.Snapshot {
			snapPath = "/v2/" + testDataRepo + "/manifests/sha256:" + hex.EncodeToString(binding.Manifest[:])
			break
		}
	}
	x.r.mu.Lock()
	savedSnap, ok := x.r.responses[snapPath]
	delete(x.r.responses, snapPath)
	x.r.mu.Unlock()
	if !ok {
		t.Fatal("current snapshot manifest absent before test")
	}
	if out, e := session.PinnedCheckpoint(ctx, nil); out != nil || e == nil {
		t.Fatal("missing current snapshot accepted", e)
	}
	x.r.mu.Lock()
	x.r.responses[snapPath] = savedSnap
	x.r.mu.Unlock()
	missingVersion := x.f.creation.Version
	missingVersion.Artifact[0] ^= 1
	if out, e := session.PinnedCheckpoint(ctx, &missingVersion); out != nil || e == nil {
		t.Fatal("unknown material accepted", e)
	}
	var anchorPath string
	for _, binding := range bindings {
		if binding.Locator == plan.Cut.Anchor {
			anchorPath = "/v2/" + testControlRepo + "/manifests/sha256:" + hex.EncodeToString(binding.Manifest[:])
			break
		}
	}
	x.r.mu.Lock()
	savedAnchor, ok := x.r.responses[anchorPath]
	delete(x.r.responses, anchorPath)
	x.r.mu.Unlock()
	if !ok {
		t.Fatal("current anchor manifest absent before test")
	}
	if out, e := session.PinnedCheckpoint(ctx, nil); out != nil || e == nil {
		t.Fatal("missing current signed anchor accepted", e)
	}
	x.r.mu.Lock()
	x.r.responses[anchorPath] = savedAnchor
	x.r.mu.Unlock()
	check()
	if x.r.publicationCounts() != beforeWrites {
		t.Fatal("post-GC observation mutated storage")
	}
	// No implicit new publication or pin update came from any view.
	if local, e := store.Read(ctx); e != nil || *local != *issued.Pin {
		t.Fatal(local, e)
	}
}
