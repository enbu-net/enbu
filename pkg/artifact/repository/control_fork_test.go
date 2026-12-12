package repository

import (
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
}
