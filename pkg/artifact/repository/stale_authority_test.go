package repository

import (
	"context"
	"crypto/sha512"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

type testDevice struct {
	Principal

	key    *age.KeyPair
	signer signing.Signer
}

func newTestDevice(t *testing.T, n byte) *testDevice {
	t.Helper()
	p, key, signer := cutDevice(t, n)
	return &testDevice{Principal: p, key: key, signer: signer}
}

func (d *testDevice) open(t *testing.T, repo *Repository) *Workspace {
	t.Helper()
	return cutWorkspace(t, t.Context(), repo, d.Device, d.key.Identity)
}

func (d *testDevice) admit(t *testing.T, repo *Repository, p *testDevice) artifact.Digest {
	t.Helper()
	id, err := d.open(t, repo).Admit(t.Context(), d.signer, d.key.Identity, &p.Principal)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (d *testDevice) remove(t *testing.T, repo *Repository, p *testDevice) artifact.Digest {
	t.Helper()
	id, err := d.open(t, repo).Remove(t.Context(), d.signer, d.key.Identity, p.Device)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// push publishes one edit against w, however old that view is by now.
func (d *testDevice) push(t *testing.T, w *Workspace, e artifact.Change) (*Publication, artifact.Digest) {
	t.Helper()
	pub, err := w.epoch.Prepare(t.Context(), w.repo.Store, w.ControlID(), d.signer, &artifact.Changes{Kind: artifact.ChangesKind, Edits: []artifact.Change{e}})
	if err != nil {
		t.Fatal(err)
	}
	id, err := pub.Publish(t.Context(), w.repo.Store)
	if err != nil {
		t.Fatal(err)
	}
	return pub, id
}

func newTestRepo(t *testing.T) (*Repository, *testDevice) {
	t.Helper()
	owner := newTestDevice(t, 0)
	repo, err := Initialize(t.Context(), storagetest.NewMemory(), artifact.ID{1}, artifact.ID{2}, owner.signer, owner.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	return repo, owner
}

// Every Control and Commit that once gave a device access stays in storage.
// Signing on top of them after the removal gives nothing back.
func TestRemovedDeviceCannotReuseEarlierAuthority(t *testing.T) {
	t.Parallel()
	repo, owner := newTestRepo(t)
	removed := newTestDevice(t, 1)
	admitted := owner.admit(t, repo, removed)
	stale := removed.open(t, repo)
	head := owner.remove(t, repo, removed)
	current := owner.open(t, repo)

	// It restores its own membership on top of the old and the new Control.
	for _, parent := range []artifact.Digest{admitted, head} {
		again := stale.controls.records[admitted].control
		again.Parents = []artifact.Digest{parent}
		persistControl(t, repo.Store, &again, removed.signer)
	}
	// It writes under the old epoch, and names the current one.
	_, old := removed.push(t, stale, edit(1, inline([]byte("A=1\n"))))
	forged := *stale
	forged.epoch, forged.controls = current.epoch, current.controls
	_, renamed := removed.push(t, &forged, edit(2, inline([]byte("B=1\n"))))

	w := owner.open(t, repo)
	if w.ControlID() != head {
		t.Fatal("a removed device moved the Control")
	}
	if !w.controls.Head.NeedsEnrollment(artifact.ID{2}, removed.Device) {
		t.Error("the removed device is a member again")
	}
	for _, id := range []artifact.Digest{old, renamed} {
		if w.AcceptedCommit(id) || slices.Contains(w.OutsideCut(), id) {
			t.Error("a removed device's Commit is accepted or offered for recovery")
		}
	}
}

// A history grant ends with the membership it was given to. Approving the
// device again does not bring it back; the administrator grants it anew.
func TestHistoryGrantDoesNotSurviveRemoval(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, owner := newTestRepo(t)
	first := owner.open(t, repo)
	_, old := owner.push(t, first, edit(1, inline([]byte("A=1\n"))))
	epoch := first.KeysID()
	device := newTestDevice(t, 1)
	owner.admit(t, repo, device)
	grant := func() {
		t.Helper()
		if _, err := owner.open(t, repo).GrantEarlierEpoch(ctx, owner.signer, owner.key.Identity, device.Device, epoch); err != nil {
			t.Fatal(err)
		}
	}
	read := func(w *Workspace) error {
		_, _, err := w.historicalCommit(ctx, repo.Store, device.Device, device.key.Identity, old)
		return err
	}
	if err := read(device.open(t, repo)); !errors.Is(err, artifact.ErrAuthority) {
		t.Fatalf("read before the grant: %v", err)
	}
	grant()
	if err := read(device.open(t, repo)); err != nil {
		t.Fatalf("read with the grant: %v", err)
	}
	owner.remove(t, repo, device)
	if err := read(owner.open(t, repo)); !errors.Is(err, artifact.ErrAuthority) {
		t.Fatalf("read after the removal: %v", err)
	}
	owner.admit(t, repo, device)
	if err := read(device.open(t, repo)); !errors.Is(err, artifact.ErrAuthority) {
		t.Fatalf("the grant from before the removal opens the epoch again: %v", err)
	}
	grant()
	if err := read(device.open(t, repo)); err != nil {
		t.Fatalf("read with a new grant: %v", err)
	}
}

// A device that accepted a removal is shown the storage as it was before.
func TestOlderControlListingDoesNotReplaceTheAcceptedOne(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, owner := newTestRepo(t)
	removed := newTestDevice(t, 1)
	owner.admit(t, repo, removed)
	before, err := repo.Store.Discover(ctx, storage.ArtifactControl)
	if err != nil {
		t.Fatal(err)
	}
	pin := owner.remove(t, repo, removed)
	stale := func(fetch bool) *Repository {
		return &Repository{Genesis: repo.Genesis, Store: storagetest.Wrap(repo.Store, storagetest.Hooks{
			Discover: func(ctx context.Context, next storage.Store, kind storage.Kind) ([]digest.Digest, error) {
				if kind == storage.ArtifactControl {
					return before, nil
				}
				return next.Discover(ctx, kind)
			},
			FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
				if rev == address(pin) && !fetch {
					return nil, storage.ErrNotFound
				}
				return next.FetchHead(ctx, kind, rev)
			},
		})}
	}
	controls, err := stale(true).OpenControls(ctx, pin)
	if err != nil || controls.Head.ID() != pin {
		t.Fatalf("an old listing replaced the accepted Control: %v", err)
	}
	if controls, err := stale(false).OpenControls(ctx, pin); !errors.Is(err, storage.ErrNotFound) || controls != nil {
		t.Fatalf("opened an older Control while the accepted one is withheld: %v", err)
	}
}

// Pruning deletes the signed Commits. Putting the same bytes back, or writing
// under the retired epoch, does not bring any of them back.
func TestPrunedCommitsCannotBeReplayed(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, owner := newTestRepo(t)
	removed := newTestDevice(t, 1)
	owner.admit(t, repo, removed)
	stale := removed.open(t, repo)
	pub, created := removed.push(t, stale, edit(1, inline([]byte("A=1\n"))))
	deletion := edit(1, nil)
	deletion.Observed = []artifact.Version{{Commit: created, Artifact: artifact.ID{1}}}
	_, deleted := owner.push(t, owner.open(t, repo), deletion)
	owner.remove(t, repo, removed)
	plan, err := owner.open(t, repo).PreparePrune(ctx, owner.signer, owner.key.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.open(t, repo).PruneAt(ctx, owner.signer.Public(), owner.key.Identity, plan); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Store.FetchHead(ctx, storage.ArtifactCommit, address(created)); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("the Commit was not pruned: %v", err)
	}

	if _, err := pub.Publish(ctx, repo.Store); err != nil {
		t.Fatal(err)
	}
	_, late := removed.push(t, stale, edit(1, inline([]byte("A=2\n"))))
	w := owner.open(t, repo)
	heads := w.register.Heads(artifact.ID{1})
	if !slices.Equal(heads, []artifact.Version{{Commit: deleted, Artifact: artifact.ID{1}}}) {
		t.Errorf("a replayed Commit changed the file: %v", heads)
	}
	if w.AcceptedCommit(late) || len(w.OutsideCut()) != 0 {
		t.Errorf("a replayed Commit is accepted or offered for recovery: %v", w.OutsideCut())
	}
}

// Receipts keep the causal links of a deleted Commit verifiable. A plan that
// also lists a Commit without one would destroy an edit nobody has accepted,
// and make later edits based on it unverifiable.
func TestPruneRefusesACommitOutsideTheCut(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo, owner := newTestRepo(t)
	writer, joiner := newTestDevice(t, 1), newTestDevice(t, 2)
	owner.admit(t, repo, writer)
	stale := writer.open(t, repo)
	_, accepted := owner.push(t, owner.open(t, repo), edit(1, inline([]byte("A=1\n"))))
	owner.admit(t, repo, joiner)
	pub, late := writer.push(t, stale, edit(2, inline([]byte("B=1\n"))))

	w := owner.open(t, repo)
	if !slices.Contains(w.OutsideCut(), late) {
		t.Fatal("the late Commit is not waiting for recovery")
	}
	next, err := w.nextControl()
	if err != nil {
		t.Fatal(err)
	}
	record := objectSet{}
	record.add(storage.ArtifactCommit, accepted)
	record.add(storage.ArtifactCommit, late)
	record.add(storage.ArtifactChanges, sha512.Sum384(pub.Payload))
	plan, err := w.rotate(ctx, owner.signer, owner.key.Identity, next, record.sorted())
	if err != nil {
		t.Fatal(err)
	}
	n, err := owner.open(t, repo).PruneAt(ctx, owner.signer.Public(), owner.key.Identity, plan)
	if !errors.Is(err, artifact.ErrInvalid) || n != 0 {
		t.Errorf("pruned %d objects of a plan that lists an unaccepted Commit: %v", n, err)
	}
	if _, err := repo.Store.FetchHead(ctx, storage.ArtifactCommit, address(late)); err != nil {
		t.Errorf("an edit waiting for recovery was deleted: %v", err)
	}
}

// The records that prove authority are never deletion targets.
func TestRetirementNamesOnlyData(t *testing.T) {
	t.Parallel()
	for kind, want := range map[storage.Kind]bool{
		storage.ArtifactCommit: true, storage.ArtifactChanges: true, storage.ArtifactManifest: true, storage.ArtifactChunk: true,
		storage.ArtifactControl: false, storage.ArtifactKeys: false, storage.ArtifactGrant: false, storage.ArtifactCheckpoint: false,
		storage.ArtifactBaseline: false, storage.ArtifactInventory: false, storage.ArtifactRetirement: false, storage.ArtifactPage: false,
	} {
		if got := (RetiredObject{Kind: kind, ID: artifact.Digest{1}}).valid(); got != want {
			t.Errorf("%s as a deletion target: %v", kind, got)
		}
	}
}
