package repository

import (
	"encoding/binary"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func pageVersion(n int) artifact.Version {
	v := artifact.Version{Artifact: artifact.ID{1}}
	binary.BigEndian.PutUint32(v.Commit[:], uint32(n+1))
	return v
}

func checkReceiptPages(t *testing.T, want []artifact.Receipt, objects int) {
	t.Helper()
	e := testEpoch(t)
	store := storagetest.NewMemory()
	const kind = storage.ArtifactInventory
	root, err := writePages(t.Context(), e, store, kind, want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := readPages[artifact.Receipt](t.Context(), e, store, kind, root)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.EqualFunc(got, want, func(a, b artifact.Receipt) bool {
		return a.Version == b.Version && slices.Equal(a.Observed, b.Observed)
	}) {
		t.Fatal("receipts changed on the way through their pages")
	}
	if ids, err := store.Discover(t.Context(), kind); err != nil || len(ids) != objects {
		t.Fatalf("%d receipts took %d objects, want %d (%v)", len(want), len(ids), objects, err)
	}
}

// Every epoch change uploads the whole inventory again, so its object count
// decides how much slower a change gets as history grows.
func TestReceiptPagesHoldManyEntries(t *testing.T) {
	t.Parallel()
	receipts := make([]artifact.Receipt, pageWidth+1)
	for i := range receipts {
		receipts[i] = artifact.Receipt{Version: pageVersion(i), Observed: []artifact.Version{}}
	}
	checkReceiptPages(t, receipts[:pageWidth], 1)
	checkReceiptPages(t, receipts, 3)
}

// Receipts that each observe the most versions an edit may name do not fit
// one object together, so their leaves end early.
func TestReceiptPagesSplitBySize(t *testing.T) {
	t.Parallel()
	observed := make([]artifact.Version, 4096)
	for i := range observed {
		observed[i] = pageVersion(i)
	}
	receipts := make([]artifact.Receipt, 7)
	for i := range receipts {
		receipts[i] = artifact.Receipt{Version: pageVersion(len(observed) + i), Observed: observed}
	}
	checkReceiptPages(t, receipts, 4)
}
