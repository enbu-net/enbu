package repository

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// branch opens one head of a fork as d sees it.
func (d *testDevice) branch(t *testing.T, repo *Repository, head artifact.Digest) *Workspace {
	t.Helper()
	graph, err := repo.ControlGraph(t.Context(), head)
	if err != nil {
		t.Fatal(err)
	}
	view := graph.withHead(head)
	epoch, err := repo.OpenEpoch(t.Context(), view, artifact.ID{2}, d.Device, d.key.Identity)
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := repo.OpenWorkspace(t.Context(), view, epoch)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func (d *testDevice) resolve(t *testing.T, repo *Repository, selected artifact.Digest) error {
	t.Helper()
	graph, err := repo.ControlGraph(t.Context(), selected)
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.ResolveControls(t.Context(), graph, artifact.ID{2}, selected, graph.Heads(), d.signer, d.key.Identity)
	return err
}

func basedOn(e artifact.Change, parent artifact.Digest) artifact.Change {
	e.Observed = []artifact.Version{{Commit: parent, Artifact: e.Artifact}}
	return e
}

// Two processes of the founder change the roster at once: one removes a
// device, the other admits one. Until the fork is resolved, the removed
// device still holds the key of the branch that kept it. What it writes there
// must not enter through the resolution that selects its removal.
func TestForkResolutionLeavesOutTheRemovedDevicesCommits(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, owner := newTestRepo(t)
	removed, joiner, peer := newTestDevice(t, 1), newTestDevice(t, 2), newTestDevice(t, 3)
	owner.admit(t, repo, removed)
	owner.admit(t, repo, peer)
	_, base := owner.push(t, owner.open(t, repo), edit(1, inline([]byte("A=1\n"))))
	_, early := removed.push(t, removed.open(t, repo), edit(2, inline([]byte("B=1\n"))))
	start := owner.open(t, repo)
	removal, err := start.Remove(ctx, owner.signer, owner.key.Identity, removed.Device)
	if err != nil {
		t.Fatal(err)
	}
	admission, err := start.Admit(ctx, owner.signer, owner.key.Identity, &joiner.Principal)
	if err != nil {
		t.Fatal(err)
	}
	other := removed.branch(t, repo, admission)
	_, late := removed.push(t, other, basedOn(edit(1, inline([]byte("A=late\n"))), base))
	// One that can never apply must not keep the fork open either.
	removed.push(t, other, basedOn(edit(5, inline([]byte("E=1\n"))), artifact.Digest{0xee}))
	peerView := peer.branch(t, repo, admission)
	_, kept := peer.push(t, peerView, edit(3, inline([]byte("C=1\n"))))
	_, dependent := peer.push(t, peerView, basedOn(edit(1, inline([]byte("A=2\n"))), late))

	if err := owner.resolve(t, repo, removal); err != nil {
		t.Fatal(err)
	}
	w := owner.open(t, repo)
	if w.AcceptedCommit(late) || slices.Contains(w.OutsideCut(), late) {
		t.Error("the removed device's Commit entered through the fork")
	}
	if !w.register.Live(artifact.Version{Commit: base, Artifact: artifact.ID{1}}) {
		t.Error("the removed device's Commit replaced a file")
	}
	if !w.AcceptedCommit(early) || !w.AcceptedCommit(kept) {
		t.Error("lost a Commit from before the removal or from a current member")
	}
	if w.AcceptedCommit(dependent) || !slices.Contains(w.OutsideCut(), dependent) {
		t.Error("a current member's edit based on the late Commit is not offered for recovery")
	}
}

// The other branch cut after the removed device replaced a member's file, so
// its baseline holds only the replacement. The member's version comes back
// from its original Commit.
func TestForkResolutionRestoresAVersionReplacedBeforeACut(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, owner := newTestRepo(t)
	removed, peer, joiner := newTestDevice(t, 1), newTestDevice(t, 2), newTestDevice(t, 3)
	owner.admit(t, repo, removed)
	owner.admit(t, repo, peer)
	start := owner.open(t, repo)
	removal, err := start.Remove(ctx, owner.signer, owner.key.Identity, removed.Device)
	if err != nil {
		t.Fatal(err)
	}
	head, err := start.Admit(ctx, owner.signer, owner.key.Identity, &joiner.Principal)
	if err != nil {
		t.Fatal(err)
	}
	view := peer.branch(t, repo, head)
	want := bytes.Repeat([]byte{7}, artifact.MaxInlineBytes+1)
	value := inline(nil)
	if value.Material, err = view.Stage(ctx, repo.Store, bytes.NewReader(want)); err != nil {
		t.Fatal(err)
	}
	_, original := peer.push(t, view, edit(1, value))
	removed.push(t, removed.branch(t, repo, head), basedOn(edit(1, inline([]byte("A=late\n"))), original))
	if _, err := owner.branch(t, repo, head).PreparePrune(ctx, owner.signer, owner.key.Identity); err != nil {
		t.Fatal(err)
	}
	if err := owner.resolve(t, repo, removal); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	if err := owner.open(t, repo).Read(ctx, artifact.Version{Commit: original, Artifact: artifact.ID{1}}, &got); err != nil || !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("read %d bytes of the member's version: %v", got.Len(), err)
	}
}

// After a branch pruned a Commit, only the author of its cut vouches for it.
func TestForkResolutionNeedsAVouchedCutForPrunedCommits(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		removes func(admin, peer *testDevice) *testDevice
		want    error
	}{
		{"the pruning administrator stays", func(_, peer *testDevice) *testDevice { return peer }, nil},
		{"the pruning administrator is removed", func(admin, _ *testDevice) *testDevice { return admin }, artifact.ErrDependency},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			repo, owner := newTestRepo(t)
			admin, peer, joiner := newTestDevice(t, 1), newTestDevice(t, 2), newTestDevice(t, 3)
			owner.admit(t, repo, admin)
			owner.admit(t, repo, peer)
			promote(t, repo, owner, admin)
			start, view := owner.open(t, repo), admin.open(t, repo)
			removal, err := start.Remove(ctx, owner.signer, owner.key.Identity, tc.removes(admin, peer).Device)
			if err != nil {
				t.Fatal(err)
			}
			head, err := view.Admit(ctx, admin.signer, admin.key.Identity, &joiner.Principal)
			if err != nil {
				t.Fatal(err)
			}
			_, pruned := admin.push(t, admin.branch(t, repo, head), edit(1, inline([]byte("A=1\n"))))
			plan, err := admin.branch(t, repo, head).PreparePrune(ctx, admin.signer, admin.key.Identity)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := admin.branch(t, repo, plan).PruneAt(ctx, admin.signer.Public(), admin.key.Identity, plan); err != nil {
				t.Fatal(err)
			}
			if _, err := repo.Store.FetchHead(ctx, storage.ArtifactCommit, address(pruned)); !errors.Is(err, storage.ErrNotFound) {
				t.Fatalf("the Commit was not pruned: %v", err)
			}
			if err := owner.resolve(t, repo, removal); !errors.Is(err, tc.want) {
				t.Fatalf("resolution: %v, want %v", err, tc.want)
			}
			if tc.want == nil && !owner.open(t, repo).AcceptedCommit(pruned) {
				t.Error("lost a pruned Commit the other branch still vouches for")
			}
		})
	}
}

// withholding hides records that are still stored.
type withholding struct {
	storage.Store

	hidden map[artifact.Digest]bool
}

func (s withholding) hides(rev digest.Digest) bool {
	for id := range s.hidden {
		if address(id) == rev {
			return true
		}
	}
	return false
}

func (s withholding) Discover(ctx context.Context, k storage.Kind) ([]digest.Digest, error) {
	revs, err := s.Store.Discover(ctx, k)
	return slices.DeleteFunc(revs, s.hides), err
}

func (s withholding) FetchHead(ctx context.Context, k storage.Kind, rev digest.Digest) ([]byte, error) {
	if s.hides(rev) {
		return nil, storage.ErrNotFound
	}
	return s.Store.FetchHead(ctx, k, rev)
}

// A record the storage withholds is not a pruned one: nothing shows that its
// author may write. A pruned Commit whose parent stays out cannot be left out
// either, because a device that applied it could no longer recover it.
func TestForkResolutionRefusesWithheldAndStrandedCommits(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, owner := newTestRepo(t)
	removed, peer, joiner := newTestDevice(t, 1), newTestDevice(t, 2), newTestDevice(t, 3)
	owner.admit(t, repo, removed)
	owner.admit(t, repo, peer)
	start := owner.open(t, repo)
	removal, err := start.Remove(ctx, owner.signer, owner.key.Identity, removed.Device)
	if err != nil {
		t.Fatal(err)
	}
	head, err := start.Admit(ctx, owner.signer, owner.key.Identity, &joiner.Principal)
	if err != nil {
		t.Fatal(err)
	}
	_, late := removed.push(t, removed.branch(t, repo, head), edit(1, inline([]byte("A=late\n"))))
	_, dependent := peer.push(t, peer.branch(t, repo, head), basedOn(edit(1, inline([]byte("A=2\n"))), late))
	// The next cut carries both without a plan to retire them.
	other := newTestDevice(t, 4)
	head, err = owner.branch(t, repo, head).Admit(ctx, owner.signer, owner.key.Identity, &other.Principal)
	if err != nil {
		t.Fatal(err)
	}
	hide := func(ids ...artifact.Digest) *Repository {
		hidden := map[artifact.Digest]bool{}
		for _, id := range ids {
			hidden[id] = true
		}
		return &Repository{Store: withholding{repo.Store, hidden}, Genesis: repo.Genesis}
	}
	if err := owner.resolve(t, hide(late, dependent), removal); !errors.Is(err, artifact.ErrDependency) {
		t.Errorf("withheld Commits: %v", err)
	}
	if _, err := owner.branch(t, repo, head).PreparePrune(ctx, owner.signer, owner.key.Identity); err != nil {
		t.Fatal(err)
	}
	// The prune stopped after deleting only the dependent Commit.
	if err := owner.resolve(t, hide(dependent), removal); !errors.Is(err, artifact.ErrDependency) {
		t.Errorf("stranded Commit: %v", err)
	}
	if err := owner.resolve(t, repo, removal); err != nil {
		t.Fatal(err)
	}
	if owner.open(t, repo).AcceptedCommit(late) {
		t.Error("the removed device's Commit entered through the fork")
	}
}

// An administrator who joined both branches late resolves the fork without the
// keys of the cuts from before it joined, when none of them retired anything.
func TestForkResolutionNeedsNoKeysFromBeforeJoining(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, owner := newTestRepo(t)
	admin, joiner := newTestDevice(t, 1), newTestDevice(t, 2)
	start := owner.open(t, repo)
	// Each branch admits the administrator after the fork, one of them only
	// after a cut the administrator holds no key for.
	left, err := start.Admit(ctx, owner.signer, owner.key.Identity, &admin.Principal)
	if err != nil {
		t.Fatal(err)
	}
	left = promoteAt(t, repo, owner, left, admin)
	right, err := start.Admit(ctx, owner.signer, owner.key.Identity, &joiner.Principal)
	if err != nil {
		t.Fatal(err)
	}
	if right, err = owner.branch(t, repo, right).Admit(ctx, owner.signer, owner.key.Identity, &admin.Principal); err != nil {
		t.Fatal(err)
	}
	right = promoteAt(t, repo, owner, right, admin)
	_, pruned := owner.push(t, owner.branch(t, repo, right), edit(1, inline([]byte("A=1\n"))))
	plan, err := owner.branch(t, repo, right).PreparePrune(ctx, owner.signer, owner.key.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.branch(t, repo, plan).PruneAt(ctx, owner.signer.Public(), owner.key.Identity, plan); err != nil {
		t.Fatal(err)
	}
	// A later cut without a plan sits between the head and the one that has it.
	later := newTestDevice(t, 3)
	if _, err := owner.branch(t, repo, plan).Admit(ctx, owner.signer, owner.key.Identity, &later.Principal); err != nil {
		t.Fatal(err)
	}
	if err := admin.resolve(t, repo, left); err != nil {
		t.Fatal(err)
	}
	if !admin.open(t, repo).AcceptedCommit(pruned) {
		t.Error("lost a pruned Commit the other branch still vouches for")
	}
}

// promote makes a member an administrator, which leaves the epoch unchanged.
func promote(t *testing.T, repo *Repository, by, device *testDevice) {
	t.Helper()
	promoteAt(t, repo, by, by.open(t, repo).ControlID(), device)
}

func promoteAt(t *testing.T, repo *Repository, by *testDevice, head artifact.Digest, device *testDevice) artifact.Digest {
	t.Helper()
	next, err := by.branch(t, repo, head).nextControl()
	if err != nil {
		t.Fatal(err)
	}
	next.Bindings = append(next.Bindings, Binding{Device: device.Device, Role: "admin"})
	slices.SortFunc(next.Bindings, compareBinding)
	return persistControl(t, repo.Store, next, by.signer)
}

// A removal on a branch that the resolution did not select ends no grant.
func TestHistoryGrantSurvivesAnUnselectedRemoval(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, owner := newTestRepo(t)
	first := owner.open(t, repo)
	_, old := owner.push(t, first, edit(1, inline([]byte("A=1\n"))))
	device, joiner := newTestDevice(t, 1), newTestDevice(t, 2)
	owner.admit(t, repo, device)
	if _, err := owner.open(t, repo).GrantEarlierEpoch(ctx, owner.signer, owner.key.Identity, device.Device, first.KeysID()); err != nil {
		t.Fatal(err)
	}
	start := owner.open(t, repo)
	if _, err := start.Remove(ctx, owner.signer, owner.key.Identity, device.Device); err != nil {
		t.Fatal(err)
	}
	admission, err := start.Admit(ctx, owner.signer, owner.key.Identity, &joiner.Principal)
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.resolve(t, repo, admission); err != nil {
		t.Fatal(err)
	}
	if _, _, err := device.open(t, repo).historicalCommit(ctx, repo.Store, device.Device, device.key.Identity, old); err != nil {
		t.Fatalf("the grant ended with a removal nobody selected: %v", err)
	}
}
