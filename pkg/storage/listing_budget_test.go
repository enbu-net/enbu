package storage

import (
	"errors"
	"testing"
)

func TestDiscoveryLimitsCoverEveryKind(t *testing.T) {
	t.Parallel()
	for _, kind := range []Kind{KindControl, KindState, KindRequest, KindCompaction, KindKeys, KindPack} {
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
	entries := listingBudget{entries: maxRawListingEntries - 1}
	if err := entries.add(""); err != nil {
		t.Fatalf("exact entry budget: %v", err)
	}
	if err := entries.add(""); !errors.Is(err, ErrDiscoveryLimit) {
		t.Fatalf("excess entry budget: %v", err)
	}
	bytes := listingBudget{bytes: maxRawListingBytes - 1}
	if err := bytes.add("x"); err != nil {
		t.Fatalf("exact byte budget: %v", err)
	}
	if err := bytes.add("x"); !errors.Is(err, ErrDiscoveryLimit) {
		t.Fatalf("excess byte budget: %v", err)
	}
}
