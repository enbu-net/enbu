package storage

import (
	"errors"
	"testing"

	"github.com/opencontainers/go-digest"
)

func TestDiscoveryLimitsCoverEveryKind(t *testing.T) {
	t.Parallel()
	for _, kind := range []Kind{ArtifactCommit, ArtifactControl, ArtifactChunk, ArtifactManifest, ArtifactChanges, ArtifactKeys, ArtifactCheckpoint, ArtifactGrant, ArtifactBaseline, ArtifactInventory, ArtifactPage, ArtifactRetirement} {
		if MaxDiscoveryRefs(kind) <= 0 {
			t.Errorf("%s has no discovery limit", kind)
		}
	}
	if MaxDiscoveryRefs("unknown") != 0 {
		t.Fatal("unknown kind has a discovery limit")
	}
}

func TestRawListingBudgetCountsMalformedAndDuplicateNames(t *testing.T) {
	t.Parallel()
	entries := ListingBudget{entries: maxRawListingEntries - 1}
	if err := entries.Add(""); err != nil {
		t.Fatalf("exact entry budget: %v", err)
	}
	if err := entries.Add(""); !errors.Is(err, ErrDiscoveryLimit) {
		t.Fatalf("excess entry budget: %v", err)
	}
	bytes := ListingBudget{bytes: maxRawListingBytes - 1}
	if err := bytes.Add("x"); err != nil {
		t.Fatalf("exact byte budget: %v", err)
	}
	if err := bytes.Add("x"); !errors.Is(err, ErrDiscoveryLimit) {
		t.Fatalf("excess byte budget: %v", err)
	}
}

func TestDiscoveryBudgetAcceptsLastReferenceOnly(t *testing.T) {
	t.Parallel()
	for _, kind := range []Kind{ArtifactCommit, ArtifactControl} {
		limit := MaxDiscoveryRefs(kind)
		refs := make([]digest.Digest, limit-1, limit)
		last := SumString("last")
		got, err := AppendDiscoveryRef(refs, kind, last)
		if err != nil || len(got) != limit || got[limit-1] != last {
			t.Fatalf("%s: last reference: %v", kind, err)
		}
		if refs, err := AppendDiscoveryRef(got, kind, last); !errors.Is(err, ErrDiscoveryLimit) || refs != nil {
			t.Fatalf("%s: expected limit error without partial output: %v", kind, err)
		}
	}
}
