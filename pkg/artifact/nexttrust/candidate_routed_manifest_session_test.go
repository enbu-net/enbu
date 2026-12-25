package nexttrust

import (
	"bytes"
	"context"
	"crypto/sha512"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

type routedManifestSessionTransport struct {
	roots     map[CandidateOCIManifestID]*CandidateOCIFixtureEncodedRoot
	manifests int
}

func (tr *routedManifestSessionTransport) ReadManifest(_ context.Context, _ CandidateFixturePlacement, id CandidateOCIManifestID, _ int) (ocispec.Descriptor, []byte, error) {
	tr.manifests++
	root := tr.roots[id]
	if root == nil {
		return ocispec.Descriptor{}, nil, ErrFixtureObjectMissing
	}
	return root.Manifest, bytes.Clone(root.ManifestBytes), nil
}
func (tr *routedManifestSessionTransport) ReadBlob(_ context.Context, _ CandidateFixturePlacement, d *ocispec.Descriptor, _ int) ([]byte, error) {
	for _, root := range tr.roots {
		for _, blob := range root.Blobs {
			if blob.Descriptor.Digest == d.Digest {
				return bytes.Clone(blob.Bytes), nil
			}
		}
	}
	return nil, ErrFixtureObjectMissing
}
func TestCandidateRoutedSameOperationManifestMissingAndExactSource(t *testing.T) {
	t.Parallel()
	a, b := []byte("synthetic immutable owner A"), []byte("synthetic immutable owner B")
	idA, idB := nextwire.ObjectID(sha512.Sum384(a)), nextwire.ObjectID(sha512.Sum384(b))
	bundles := []CandidateFixtureBundle{{Role: CandidateFixtureAnchorControl, Owner: nextwire.RecordRef{Statement: nextwire.StatementID{1}, Object: idA}, Objects: [][]byte{a}}, {Role: CandidateFixtureAnchorControl, Owner: nextwire.RecordRef{Statement: nextwire.StatementID{2}, Object: idB}, Objects: [][]byte{b}}}
	_, locs, err := BuildCandidateFixtureReader(bundles, CandidateFixtureReaderBudget{MaxRoots: 2, MaxObjects: 2, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	budget := CandidateOCIBudget{MaxRoots: 2, MaxManifestBytes: 1 << 20, MaxObjectsPerRoot: 2}
	tr := &routedManifestSessionTransport{roots: make(map[CandidateOCIManifestID]*CandidateOCIFixtureEncodedRoot)}
	bindings := make([]CandidateOCIRootBinding, len(locs))
	for i := range locs {
		enc, e := EncodeCandidateOCIFixtureRoot(&bundles[i], &locs[i], budget)
		if e != nil {
			t.Fatal(e)
		}
		tr.roots[enc.Binding.Manifest] = enc
		bindings[i] = enc.Binding
	}
	source, err := NewCandidateFixtureOCIReader(tr, bindings, budget)
	if err != nil {
		t.Fatal(err)
	}
	session := &candidateOCIReadSession{source: source, manifests: make(map[CandidateFixtureLocator]map[nextwire.ObjectID]ocispec.Descriptor)}
	if raw, e := session.Get(t.Context(), &locs[0], idA, 128); e != nil || !bytes.Equal(raw, a) || tr.manifests != 1 {
		t.Fatal(raw, e, tr.manifests)
	}
	if got, e := candidateCaptureRoutedManifest(t.Context(), source, &locs[0], bindings[0].Manifest, session); e != nil || len(got) != 1 || tr.manifests != 1 {
		t.Fatal(got, e, tr.manifests)
	}
	if got, e := candidateCaptureRoutedManifest(t.Context(), source, &locs[0], bindings[1].Manifest, session); got != nil || !errors.Is(e, ErrReference) || tr.manifests != 1 {
		t.Fatal(got, e, tr.manifests)
	}
	other, err := NewCandidateFixtureOCIReader(tr, bindings, budget)
	if err != nil {
		t.Fatal(err)
	}
	if got, e := candidateCaptureRoutedManifest(t.Context(), other, &locs[0], bindings[0].Manifest, session); got != nil || !errors.Is(e, ErrReference) || tr.manifests != 1 {
		t.Fatal(got, e, tr.manifests)
	}
	// The actual operation did not fetch B. The capture must look for it
	// independently and fail if it is missing, regardless of A's cache.
	delete(tr.roots, bindings[1].Manifest)
	if got, e := candidateCaptureRoutedManifest(t.Context(), source, &locs[1], bindings[1].Manifest, session); got != nil || !errors.Is(e, ErrFixtureObjectMissing) || tr.manifests != 2 {
		t.Fatal(got, e, tr.manifests)
	}
	// Next operation never inherits the previous session's availability.
	delete(tr.roots, bindings[0].Manifest)
	if got, e := candidateCaptureRoutedManifest(t.Context(), source, &locs[0], bindings[0].Manifest, nil); got != nil || !errors.Is(e, ErrFixtureObjectMissing) || tr.manifests != 3 {
		t.Fatal(got, e, tr.manifests)
	}
}
