package artifact

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestControlForkStopsAndAuthorizedResolutionJoins(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	founder, _, signer := cutDevice(t, 2)
	repo, err := Initialize(ctx, store, ID{1}, ID{2}, signer, founder.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	controls, err := repo.OpenControls(ctx, Digest{})
	if err != nil {
		t.Fatal(err)
	}
	root := controls.Head
	child := root.control
	publish := func(c *Control) Digest {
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
	child.Parents = []Digest{root.id}
	child.Policy = append(policy.DefaultSource(), '\n')
	left := publish(&child)
	child.Policy = append(policy.DefaultSource(), '\n', '\n')
	right := publish(&child)
	if _, err := repo.OpenControls(ctx, left); !errors.Is(err, ErrControlFork) {
		t.Fatal(err)
	}
	child.Parents = []Digest{left, right}
	if compareDigest(left, right) > 0 {
		child.Parents[0], child.Parents[1] = right, left
	}
	resolved := publish(&child)
	view, err := repo.OpenControls(ctx, left)
	if err != nil || view.Head.ID() != resolved {
		t.Fatal(err)
	}
}
