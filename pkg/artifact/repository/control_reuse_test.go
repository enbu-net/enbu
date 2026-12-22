package repository

import (
	"context"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

// countReads counts the Control reads of repo's store from now on.
func countReads(repo *Repository) map[digest.Digest]int {
	reads := map[digest.Digest]int{}
	repo.Store = storagetest.Wrap(repo.Store, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, id digest.Digest) ([]byte, error) {
			reads[id]++
			return next.FetchHead(ctx, kind, id)
		},
	})
	return reads
}

// A second open in the same operation (after publishing, to accept or to
// refresh) reads and verifies only the Control that is new.
func TestReopenVerifiesOnlyNewControls(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, tip := controlHistory(t, 4)
	first, err := repo.OpenControls(ctx, tip)
	if err != nil || first.Head.ID() != tip {
		t.Fatal(err)
	}
	signer, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	defer signer.Close()
	body := first.Head.control
	body.Parents = []artifact.Digest{tip}
	body.Spaces = slices.Clone(body.Spaces) // never edit a verified record
	body.Spaces[0].Labels = map[string]string{"revision": "next"}
	wire, next, err := body.Sign(signer)
	if err != nil {
		t.Fatal(err)
	}
	if err := publishManagement(ctx, repo.Store, storage.ArtifactControl, next, wire); err != nil {
		t.Fatal(err)
	}
	reads := countReads(repo)
	again, err := repo.OpenControls(ctx, tip)
	if err != nil || again.Head.ID() != next || len(again.records) != 6 {
		t.Fatalf("reopen: %v head=%x want %x records=%d", err, again.Head.ID(), next, len(again.records))
	}
	if len(reads) != 1 || reads[address(next)] != 1 {
		t.Fatalf("reopen read %v, want only the new Control once", reads)
	}
	// Every ancestor is indexed as a fresh walk would have indexed it.
	for id, v := range first.records {
		if again.records[id] != v {
			t.Fatalf("ancestor %x not reused", id)
		}
	}
}

// A Control that failed verification is never remembered: every open
// reads and rejects it again.
func TestReopenNeverRemembersRejectedControls(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, tip := controlHistory(t, 1)
	first, err := repo.OpenControls(ctx, tip)
	if err != nil {
		t.Fatal(err)
	}
	stranger, err := signing.NewSoftwareSigner(append(make([]byte, signing.SoftwareSeedSize-1), 1))
	if err != nil {
		t.Fatal(err)
	}
	defer stranger.Close()
	body := first.Head.control
	body.Parents = []artifact.Digest{tip}
	body.Spaces = slices.Clone(body.Spaces)
	body.Spaces[0].Labels = map[string]string{"revision": "forged"}
	wire, forged, err := body.Sign(stranger)
	if err != nil {
		t.Fatal(err)
	}
	if err := publishManagement(ctx, repo.Store, storage.ArtifactControl, forged, wire); err != nil {
		t.Fatal(err)
	}
	reads := countReads(repo)
	for range 2 {
		controls, err := repo.OpenControls(ctx, tip)
		if err != nil || controls.Head.ID() != tip || controls.records[forged] != nil {
			t.Fatalf("forged Control accepted: %v", err)
		}
	}
	if repo.verifiedControl(forged) != nil || reads[address(forged)] != 2 {
		t.Fatalf("forged Control remembered or not reread: %d reads", reads[address(forged)])
	}
}

// When only part of a head's ancestry is remembered, the reopen falls back
// to reading and verifying what is missing, and reaches the same history.
func TestReopenFallsBackWhenAncestryIsPartlyRemembered(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, tip := controlHistory(t, 4)
	first, err := repo.OpenControls(ctx, tip)
	if err != nil {
		t.Fatal(err)
	}
	parent := first.Head.control.Parents[0]
	repo.verifiedMu.Lock()
	delete(repo.verified, parent)
	repo.verifiedMu.Unlock()
	reads := countReads(repo)
	again, err := repo.OpenControls(ctx, tip)
	if err != nil || again.Head.ID() != tip || len(again.records) != len(first.records) {
		t.Fatalf("reopen: %v records=%d want %d", err, len(again.records), len(first.records))
	}
	if reads[address(parent)] != 1 {
		t.Fatalf("forgotten ancestor read %d times, want once", reads[address(parent)])
	}
	if repo.verifiedControl(parent) == nil {
		t.Fatal("ancestor verified again but not remembered")
	}
}

// Every Control reused from memory is noted to the store, which may need
// its manifest to locate a dependency it never fetched.
func TestReopenNotesReusedControls(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, tip := controlHistory(t, 3)
	first, err := repo.OpenControls(ctx, tip)
	if err != nil {
		t.Fatal(err)
	}
	noted := &notingStore{Store: repo.Store}
	repo.Store = noted
	if _, err := repo.OpenControls(ctx, tip); err != nil {
		t.Fatal(err)
	}
	for id := range first.records {
		if !slices.Contains(noted.roots, address(id)) {
			t.Fatalf("reused Control %x not noted", id)
		}
	}
	// Genesis is loaded first; past it, a descendant comes before its parent,
	// as a fresh walk would have fetched them.
	parent := first.Head.control.Parents[0]
	if slices.Index(noted.roots, address(tip)) > slices.Index(noted.roots, address(parent)) {
		t.Fatalf("noted %v, want the head before its parent", noted.roots)
	}
}

type notingStore struct {
	storage.Store
	roots []digest.Digest
}

func (n *notingStore) NoteArtifactRoot(kind storage.Kind, rev digest.Digest) {
	if kind == storage.ArtifactControl {
		n.roots = append(n.roots, rev)
	}
}
