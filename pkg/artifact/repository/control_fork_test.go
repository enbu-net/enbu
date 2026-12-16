package repository

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestControlForkStopsAndAuthorizedResolutionJoins(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	founder, _, signer := cutDevice(t, 2)
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	controls, err := repo.OpenControls(ctx, artifact.Digest{})
	if err != nil {
		t.Fatal(err)
	}
	root := controls.Head
	child := root.control
	publish := func(c *Control) artifact.Digest {
		t.Helper()
		wire, id, err := c.Sign(signer)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Publish(ctx, storage.Object{Kind: storage.ArtifactControl, Rev: address(id), Head: wire}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	child.Parents = []artifact.Digest{root.id}
	child.Policy = append(policy.DefaultSource(), '\n')
	left := publish(&child)
	child.Policy = append(policy.DefaultSource(), '\n', '\n')
	right := publish(&child)
	if _, err := repo.OpenControls(ctx, left); !errors.Is(err, artifact.ErrControlFork) {
		t.Fatal(err)
	}
	child.Parents = []artifact.Digest{left, right}
	if artifact.CompareDigest(left, right) > 0 {
		child.Parents[0], child.Parents[1] = right, left
	}
	resolved := publish(&child)
	view, err := repo.OpenControls(ctx, left)
	if err != nil || view.Head.ID() != resolved {
		t.Fatal(err)
	}
	checkUncachedJoin(t, repo, child.Parents, resolved)
}

// Exercise the same signed join with neither drafts nor links retained.
// The first lookup may skip a run of verified parents before descending.
func checkUncachedJoin(t *testing.T, repo *Repository, parents []artifact.Digest, resolved artifact.Digest) {
	t.Helper()
	ctx := t.Context()
	for warm := 0; warm <= len(parents); warm++ {
		loader := newControlLoader(repo, newControls())
		for _, id := range parents[:warm] {
			if err := loader.load(ctx, id); err != nil {
				t.Fatal(err)
			}
		}
		loader.edgeBudget, loader.draftBudget = 0, 0
		if warm == len(parents) {
			// One begin and one link read; finish separately rechecks the draft.
			loader.readsLeft = 2
		}
		if err := loader.load(ctx, resolved); err != nil || loader.controls.records[resolved] == nil {
			t.Fatalf("join with %d verified parents: %v", warm, err)
		}
	}
}

func TestControlResolutionAuthorizesTheAtomicChange(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	founder, key, signer := cutDevice(t, 2)
	scope := artifact.ID{2}
	repo, err := Initialize(ctx, store, artifact.ID{1}, scope, signer, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	base, err := repo.OpenControls(ctx, repo.Genesis)
	if err != nil {
		t.Fatal(err)
	}
	next := base.Head.control
	next.Parents = []artifact.Digest{repo.Genesis}
	original := policy.DefaultSource()
	guard := []byte(`allow_change if {
		actions := {req.action | some req in input.change.required}
		not needs_compaction(actions)`)
	next.Policy = bytes.Replace(original, []byte("allow_change if {"), guard, 1)
	if bytes.Equal(next.Policy, original) {
		t.Fatal("policy fixture did not install its additional condition")
	}
	next.Policy = append(next.Policy, []byte(`
needs_compaction(actions) if {
	"policy.change" in actions
	not "history.compact" in actions
}
`)...)
	left := persistControl(t, store, &next, signer)
	next.Policy = append(policy.DefaultSource(), '\n')
	right := persistControl(t, store, &next, signer)
	branches, err := repo.ControlGraph(ctx, repo.Genesis)
	if err != nil || len(branches.Heads()) != 2 {
		t.Fatalf("open fork: %v", err)
	}
	resolved, err := repo.ResolveControls(ctx, branches, scope, right, branches.Heads(), signer, key.Identity)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := repo.OpenControls(ctx, left)
	if err != nil || fresh.Head.ID() != resolved {
		t.Fatalf("verify multi-action resolution from cold: %v", err)
	}
}
