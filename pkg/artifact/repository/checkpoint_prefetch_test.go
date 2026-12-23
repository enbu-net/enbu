package repository

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestCheckpointLeafPrefetchPreservesOrderAndBounds(t *testing.T) {
	t.Parallel()
	e := testEpoch(t)
	store := storagetest.NewMemory()
	want := make([]uint64, 5*pageWidth)
	for i := range want {
		want[i] = uint64(i)
	}
	const kind = storage.ArtifactInventory
	root, err := writePages(t.Context(), e, store, kind, want)
	if err != nil {
		t.Fatal(err)
	}
	var p page[uint64]
	if err := e.get(t.Context(), store, kind, root, &p); err != nil || len(p.Children) != 5 {
		t.Fatal(p, err)
	}
	probe := &historyProbeStore{Store: store, parallel: true, kind: kind, gate: make(chan struct{}), pair: [2]digest.Digest{address(p.Children[0]), address(p.Children[1])}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got, err := readPages[uint64](ctx, e, probe, kind, root)
	if err != nil || !slices.Equal(got, want) || probe.peak.Load() != 2 || probe.reads.Load() != 6 {
		t.Fatal(got, err, probe.peak.Load(), probe.reads.Load())
	}
	probe.missing = address(p.Children[1])
	if got, err := readPages[uint64](ctx, e, probe, kind, root); got != nil || !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(got, err)
	}
	probe.missing = ""
	probe.fail = address(p.Children[0])
	if got, err := readPages[uint64](ctx, e, probe, kind, root); got != nil || !errors.Is(err, storage.ErrCorrupt) {
		t.Fatal(got, err)
	}
}

func TestCheckpointLeafPrefetchRejectsRepeatedAddressBeforeReadingIt(t *testing.T) {
	t.Parallel()
	e := testEpoch(t)
	store := storagetest.NewMemory()
	const kind = storage.ArtifactInventory
	leaf, err := writePages(t.Context(), e, store, kind, []uint64{1})
	if err != nil {
		t.Fatal(err)
	}
	root, err := e.put(t.Context(), store, kind, &page[uint64]{Kind: "inventory", Level: 1, Entries: []uint64{}, Children: []artifact.Digest{leaf, leaf}})
	if err != nil {
		t.Fatal(err)
	}
	probe := &historyProbeStore{Store: store, parallel: true, kind: kind}
	got, err := readPages[uint64](t.Context(), e, probe, kind, root)
	if got != nil || !errors.Is(err, artifact.ErrInvalid) || probe.reads.Load() != 2 || probe.peak.Load() != 1 {
		t.Fatal(got, err, probe.reads.Load(), probe.peak.Load())
	}
}

func TestCheckpointLeafPrefetchAcrossInteriorPages(t *testing.T) {
	t.Parallel()
	e := testEpoch(t)
	store := storagetest.NewMemory()
	want := make([]uint64, (pageWidth+1)*pageWidth)
	for i := range want {
		want[i] = uint64(i)
	}
	const kind = storage.ArtifactInventory
	root, err := writePages(t.Context(), e, store, kind, want)
	if err != nil {
		t.Fatal(err)
	}
	var top, branch page[uint64]
	if err := e.get(t.Context(), store, kind, root, &top); err != nil || len(top.Children) != 2 {
		t.Fatal(top, err)
	}
	if err := e.get(t.Context(), store, kind, top.Children[0], &branch); err != nil || len(branch.Children) != pageWidth {
		t.Fatal(branch, err)
	}
	probe := &historyProbeStore{Store: store, parallel: true, kind: kind, gate: make(chan struct{}), pair: [2]digest.Digest{address(branch.Children[0]), address(branch.Children[1])}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got, err := readPages[uint64](ctx, e, probe, kind, root)
	if err != nil || !slices.Equal(got, want) || probe.peak.Load() != 2 || probe.reads.Load() != 20 {
		t.Fatal(got, err, probe.peak.Load(), probe.reads.Load())
	}
}
