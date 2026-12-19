package repository

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestPruneKeepsBaseline(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	owner, key, signer := cutDevice(t, 0)
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, owner.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	workspace := cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	material, err := workspace.Stage(ctx, store, bytes.NewReader(bytes.Repeat([]byte{3}, artifact.MaxInlineBytes+1)))
	if err != nil {
		t.Fatal(err)
	}
	value := inline(nil)
	value.Material = material
	id, err := workspace.StageEdit(ctx, store, signer, []artifact.Change{edit(1, value)})
	if err != nil {
		t.Fatal(err)
	}
	workspace = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	confirmed, err := workspace.PreparePrune(ctx, signer, key.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.FetchHead(ctx, storage.ArtifactCommit, address(id)); err != nil {
		t.Fatal(err)
	}
	workspace = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	if n, err := workspace.PruneAt(ctx, signer.Public(), key.Identity, confirmed); err != nil || n != 4 {
		t.Fatal(n, err)
	}
	if _, err := store.FetchHead(ctx, storage.ArtifactCommit, address(id)); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(err)
	}
	workspace = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	var restored bytes.Buffer
	if err := workspace.Read(ctx, artifact.Version{Commit: id, Artifact: artifact.ID{1}}, &restored); err != nil || restored.Len() != artifact.MaxInlineBytes+1 {
		t.Fatal(err)
	}
	if n, err := workspace.PruneAt(ctx, signer.Public(), key.Identity, confirmed); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

type deletionGraph struct {
	storage.Store
	attempts  []storage.Kind
	loseReply bool
}

func (g *deletionGraph) UsesArtifactGraph() bool { return true }

func (g *deletionGraph) Delete(ctx context.Context, kind storage.Kind, rev digest.Digest) error {
	g.attempts = append(g.attempts, kind)
	if err := g.Store.Delete(ctx, kind, rev); err != nil {
		return err
	}
	if g.loseReply {
		g.loseReply = false
		return context.DeadlineExceeded
	}
	return nil
}

func TestPruneGraphResumesByRootAfterLostReply(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	graph := &deletionGraph{Store: storagetest.NewMemory()}
	owner, key, signer := cutDevice(t, 0)
	repo, err := Initialize(ctx, storage.MapErrors(graph, func(err error) error { return err }), artifact.ID{1}, artifact.ID{2}, signer, owner.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	for _, item := range []byte{1, 2} {
		v := inline(nil)
		v.Material, err = w.Stage(ctx, graph, bytes.NewReader(bytes.Repeat([]byte{item}, artifact.MaxInlineBytes+1)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.StageEdit(ctx, graph, signer, []artifact.Change{edit(item, v)}); err != nil {
			t.Fatal(err)
		}
	}
	w = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	confirmed, err := w.PreparePrune(ctx, signer, key.Identity)
	if err != nil {
		t.Fatal(err)
	}
	w = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	if _, err := w.PruneAt(ctx, signer.Public(), key.Identity, repo.Genesis); !errors.Is(err, artifact.ErrAuthority) || len(graph.attempts) > 0 {
		t.Fatalf("unexpected pruning without a confirmed inventory: %v, attempts %v", err, graph.attempts)
	}
	graph.loseReply = true
	if n, err := w.PruneAt(ctx, signer.Public(), key.Identity, confirmed); !errors.Is(err, context.DeadlineExceeded) || n != 0 {
		t.Fatal(n, err)
	}
	w = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	if n, err := w.PruneAt(ctx, signer.Public(), key.Identity, confirmed); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if n, err := w.PruneAt(ctx, signer.Public(), key.Identity, confirmed); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	for _, kind := range graph.attempts {
		if kind != storage.ArtifactCommit {
			t.Fatalf("unexpected deletion of %s", kind)
		}
	}
	if ids, err := graph.Discover(ctx, storage.ArtifactCommit); err != nil || len(ids) != 0 {
		t.Fatal(ids, err)
	}
	w = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	if len(w.Query()) != 2 {
		t.Fatal("lost baseline after deleting roots")
	}
}

// A listing that lacks a target proves nothing: only a direct read that
// reports the object absent may end a prune, and an unknown state is an error.
func TestPrunePendingDoesNotTrustListing(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	memory := storagetest.NewMemory()
	transient := errors.New("registry unavailable")
	var stale, failRead bool
	store := storagetest.Wrap(memory, storagetest.Hooks{
		Discover: func(ctx context.Context, next storage.Store, kind storage.Kind) ([]digest.Digest, error) {
			if stale && kind != storage.ArtifactControl {
				return nil, nil
			}
			return next.Discover(ctx, kind)
		},
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, id digest.Digest) ([]byte, error) {
			if failRead && (RetiredObject{Kind: kind, ID: artifact.Digest{1}}).valid() {
				return nil, transient
			}
			return next.FetchHead(ctx, kind, id)
		},
	})
	owner, key, signer := cutDevice(t, 0)
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, owner.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	if _, err := w.StageEdit(ctx, store, signer, []artifact.Change{edit(1, inline([]byte("old")))}); err != nil {
		t.Fatal(err)
	}
	w = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	confirmed, err := w.PreparePrune(ctx, signer, key.Identity)
	if err != nil {
		t.Fatal(err)
	}
	w = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	stale = true
	if pending, err := w.PrunePending(ctx, signer.Public(), key.Identity, confirmed); err != nil || !pending {
		t.Fatalf("stale listing hid a retired Commit: pending=%v, %v", pending, err)
	}
	failRead = true
	if pending, err := w.PrunePending(ctx, signer.Public(), key.Identity, confirmed); !errors.Is(err, transient) || pending {
		t.Fatalf("unknown state read as complete: pending=%v, %v", pending, err)
	}
	failRead = false
	if n, err := w.PruneAt(ctx, signer.Public(), key.Identity, confirmed); err != nil || n == 0 {
		t.Fatal(n, err)
	}
	if pending, err := w.PrunePending(ctx, signer.Public(), key.Identity, confirmed); err != nil || pending {
		t.Fatalf("after deletion: pending=%v, %v", pending, err)
	}
}
