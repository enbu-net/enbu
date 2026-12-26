//go:build enbu_next_candidate

package nextcandidate_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"slices"
	"testing"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

func checkColdBootstrapWitness(t *testing.T, f *taggedWorkspaceFixture, svc *nextissuancelocal.Service, store *nextpinlocal.Store, w *nextissuancelocal.ScaleBootstrapWitness, identity nextissuancelocal.CandidateScaleIdentityProvider, want *nextissuancelocal.ScaleWorkspaceStatus) {
	t.Helper()
	ctx := t.Context()
	counts := func() (int, int, int) {
		f.r.mu.Lock()
		defer f.r.mu.Unlock()
		return f.r.manifestReads, f.r.blobReads, f.r.writes
	}
	m0, b0, o0 := counts()
	cold, err := svc.ReconstructScaleStatusSession(ctx, w, f.budget, identity)
	if err != nil {
		t.Fatal("actual cold session", err)
	}
	m1, b1, o1 := counts()
	if o1 != o0 || m1 <= m0 || b1 <= b0 {
		t.Fatal("cold replay was not read-only actual transport")
	}
	status, err := cold.Status(ctx)
	if err != nil || status.LocalGeneration != want.LocalGeneration || status.Verified.Pin != want.Verified.Pin || status.Verified.KeyGeneration != want.Verified.KeyGeneration || !slices.Equal(status.Verified.Live, want.Verified.Live) || status.Verified.HistoryPages != want.Verified.HistoryPages {
		t.Fatal(status, err)
	}
	m2, b2, o2 := counts()
	if o2 != o1 {
		t.Fatal("pinned read wrote")
	}
	t.Logf("cold actual two-cut authority reconstruction GET %d manifests/%d blobs; subsequent pinned status GET %d/%d", m1-m0, b1-b0, m2-m1, b2-b1)
	deny := func(wrong *nextissuancelocal.ScaleBootstrapWitness, id nextissuancelocal.CandidateScaleIdentityProvider) {
		t.Helper()
		_, _, before := counts()
		if got, e := svc.ReconstructScaleStatusSession(ctx, wrong, f.budget, id); got != nil || e == nil {
			t.Fatal("invalid historical witness accepted", e)
		}
		_, _, after := counts()
		if after != before {
			t.Fatal("invalid cold bootstrap wrote")
		}
	}
	bad := *w
	bad.Steps = bad.Steps[:1]
	deny(&bad, identity)
	bad = *w
	bad.Steps = slices.Clone(w.Steps)
	bad.Steps[0], bad.Steps[1] = bad.Steps[1], bad.Steps[0]
	deny(&bad, identity)
	bad = *w
	bad.Steps = slices.Clone(w.Steps)
	first := *bad.Steps[0].Admission
	first.Approval.Name = "incorrect authority label"
	bad.Steps[0].Admission = &first
	deny(&bad, identity)
	bad = *w
	bad.Steps = slices.Clone(w.Steps)
	second := *bad.Steps[1].DeviceAdmission
	second.Existing.Approval[0] ^= 1
	bad.Steps[1].DeviceAdmission = &second
	deny(&bad, identity)
	bad = *w
	bad.Steps = slices.Clone(w.Steps)
	first = *bad.Steps[0].Admission
	first.Approval.ExpectedNonce[0] ^= 1
	bad.Steps[0].Admission = &first
	deny(&bad, identity)
	bad = *w
	bad.MaxRetained = 0
	deny(&bad, identity)
	bad = *w
	bad.MaxRoutes = 0
	deny(&bad, identity)
	// Declaring an already used Join as a separate future binding cannot
	// expand the trusted root set.
	bad = *w
	bad.KnownJoins = []nexttrust.CandidateFixtureLocator{w.Steps[1].DeviceAdmission.Admission.Approval.Join}
	deny(&bad, identity)
	_, wrong := device(t, 100)
	deny(w, func(_ context.Context) (*agefile.HybridIdentity, error) { return wrong.Identity, nil })
	// A real immutable transport manifest corrupted at the exact known
	// root cannot be substituted by an old/other root or trusted hint map.
	path := ""
	for _, binding := range f.bindings {
		if binding.Locator == w.Steps[1].Cut.Anchor {
			path = "/v2/" + controlRepo + "/manifests/sha256:" + hex.EncodeToString(binding.Manifest[:])
			break
		}
	}
	if path == "" {
		t.Fatal("expected exact control descriptor")
	}
	f.r.mu.Lock()
	saved, ok := f.r.objects[path]
	if ok {
		bad := saved
		bad.raw = bytes.Clone(saved.raw)
		bad.raw[0] ^= 1
		f.r.objects[path] = bad
	}
	f.r.mu.Unlock()
	if !ok {
		t.Fatal("expected actual manifest")
	}
	deny(w, identity)
	f.r.mu.Lock()
	delete(f.r.objects, path)
	f.r.mu.Unlock()
	deny(w, identity)
	f.r.mu.Lock()
	f.r.objects[path] = saved
	f.r.mu.Unlock()
	// A descriptor for a different actual prior manifest is not an
	// alternative owner binding for the current signed control root.
	mixed := slices.Clone(f.bindings)
	var wrongManifest nexttrust.CandidateOCIManifestID
	for _, binding := range mixed {
		if binding.Locator == w.Steps[0].Cut.Anchor {
			wrongManifest = binding.Manifest
		}
	}
	for i := range mixed {
		if mixed[i].Locator == w.Steps[1].Cut.Anchor {
			mixed[i].Manifest = wrongManifest
		}
	}
	mixedSvc, e := nextissuancelocal.NewMembership(store, f.host, controlRepo, dataRepo, mixed, nextfixtureoci.LocalFixturePublicationBudget{Roots: f.oci, MaxBlobBytes: recordLimit, MaxPublishedBytes: 16 << 20, Mode: nextfixtureoci.ReuseUploadedBlobInOperation})
	if e == nil {
		if got, e := mixedSvc.ReconstructScaleStatusSession(ctx, w, f.budget, identity); got != nil || e == nil {
			t.Fatal("mixed actual owner binding accepted", e)
		}
	}

}
