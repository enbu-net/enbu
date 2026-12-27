package repository

import (
	"context"
	"crypto/sha512"
	"errors"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

// replayObjects republishes every object of one storage in another, as a
// provider or anyone with storage access can.
func replayObjects(t *testing.T, from, to storage.Store) {
	t.Helper()
	for _, kind := range []storage.Kind{
		storage.ArtifactKeys, storage.ArtifactGrant, storage.ArtifactCheckpoint, storage.ArtifactBaseline,
		storage.ArtifactInventory, storage.ArtifactRetirement, storage.ArtifactManifest, storage.ArtifactChunk,
		storage.ArtifactChanges, storage.ArtifactCommit, storage.ArtifactControl,
	} {
		revs, err := from.Discover(t.Context(), kind)
		if err != nil {
			t.Fatal(err)
		}
		for _, rev := range revs {
			head, err := from.FetchHead(t.Context(), kind, rev)
			if err != nil {
				t.Fatal(err)
			}
			if err := to.Publish(t.Context(), storage.Object{Kind: kind, Rev: rev, Head: head}); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// One device signs in two workspaces. Nothing it signed in one takes effect
// in the other, even when a founder reused the workspace and scope IDs: a
// Commit names its Control, and every Control descends from the pinned genesis.
func TestSignedRecordsDoNotTransferToAnotherWorkspace(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		other artifact.ID
	}{{"another workspace ID", artifact.ID{9}}, {"the same workspace ID", artifact.ID{1}}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			p, key, signer := cutDevice(t, 1)
			member, _, _ := cutDevice(t, 2)
			source, target := storagetest.NewMemory(), storagetest.NewMemory()
			from, err := Initialize(ctx, source, tc.other, artifact.ID{2}, signer, p.Recipient)
			if err != nil {
				t.Fatal(err)
			}
			w := cutWorkspace(t, ctx, from, p.Device, key.Identity)
			if _, err := w.StageEdit(ctx, source, signer, []artifact.Change{edit(1, inline([]byte("A=1\n")))}); err != nil {
				t.Fatal(err)
			}
			// A cut adds a successor Control, Keys and a Checkpoint.
			if _, err := cutWorkspace(t, ctx, from, p.Device, key.Identity).Admit(ctx, signer, key.Identity, &member); err != nil {
				t.Fatal(err)
			}
			w = cutWorkspace(t, ctx, from, p.Device, key.Identity)
			if _, err := w.StageEdit(ctx, source, signer, []artifact.Change{edit(2, inline([]byte("B=1\n")))}); err != nil {
				t.Fatal(err)
			}

			to, err := Initialize(ctx, target, artifact.ID{1}, artifact.ID{2}, signer, p.Recipient)
			if err != nil {
				t.Fatal(err)
			}
			replayObjects(t, source, target)
			got := cutWorkspace(t, ctx, to, p.Device, key.Identity)
			if got.ControlID() != to.Genesis || len(got.controls.records) != 1 {
				t.Error("a Control of the other workspace was accepted")
			}
			if len(got.Query()) != 0 || len(got.OutsideCut()) != 0 {
				t.Errorf("a Commit of the other workspace was accepted: %d files, %d in recovery", len(got.Query()), len(got.OutsideCut()))
			}
		})
	}
}

// Whoever controls storage serves the signed Commit for one file with the
// encrypted changes of another. The signature covers the payload address.
func TestCommitDoesNotAcceptAnotherArtifactsChanges(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	p, key, signer := cutDevice(t, 1)
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, p.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, p.Device, key.Identity)
	publish := func(e artifact.Change) (*Publication, artifact.Digest) {
		t.Helper()
		pub, err := w.epoch.Prepare(ctx, store, repo.Genesis, signer, &artifact.Changes{Kind: artifact.ChangesKind, Edits: []artifact.Change{e}})
		if err != nil {
			t.Fatal(err)
		}
		id, err := pub.Publish(ctx, store)
		if err != nil {
			t.Fatal(err)
		}
		return pub, id
	}
	one, first := publish(edit(1, inline([]byte("A=1\n"))))
	two, second := publish(edit(2, inline([]byte("B=1\n"))))

	repo.Store = storagetest.Wrap(store, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
			if rev == storage.Sum(one.Payload) {
				return two.Payload, nil
			}
			return next.FetchHead(ctx, kind, rev)
		},
	})
	view := cutWorkspace(t, ctx, repo, p.Device, key.Identity)
	if view.AcceptedCommit(first) || !view.AcceptedCommit(second) {
		t.Fatal("a Commit took the changes of another file")
	}

	// A signature does not cover a rewritten payload address, nor does a
	// device outside the workspace gain anything by signing one itself.
	repo.Store = store
	var envelope signed
	var body Commit
	if err := errors.Join(artifact.DecodeFrame(one.Commit, &envelope), artifact.DecodeFrame(envelope.Body, &body)); err != nil {
		t.Fatal(err)
	}
	body.Payload = sha512.Sum384(two.Payload)
	if envelope.Body, err = artifact.EncodeFrame(&body); err != nil {
		t.Fatal(err)
	}
	moved, err := artifact.EncodeFrame(&envelope)
	if err != nil {
		t.Fatal(err)
	}
	_, _, outsider := cutDevice(t, 5)
	resigned, _, err := body.Sign(outsider)
	if err != nil {
		t.Fatal(err)
	}
	for _, wire := range [][]byte{moved, resigned} {
		if err := store.Publish(ctx, storage.Object{Kind: storage.ArtifactCommit, Rev: storage.Sum(wire), Head: wire}); err != nil {
			t.Fatal(err)
		}
	}
	// A writer cannot name a version of one file as the parent of another.
	crossed := edit(3, inline([]byte("C=1\n")))
	crossed.Observed = []artifact.Version{{Commit: first, Artifact: artifact.ID{3}}}
	_, wrongParent := publish(crossed)
	view = cutWorkspace(t, ctx, repo, p.Device, key.Identity)
	for _, id := range []artifact.Digest{sha512.Sum384(moved), sha512.Sum384(resigned), wrongParent} {
		if view.AcceptedCommit(id) {
			t.Error("accepted a transferred change")
		}
	}
	if len(view.Query()) != 2 {
		t.Errorf("got %d files, want the 2 published ones", len(view.Query()))
	}
}

// All statements share one signature domain; the signed kind and the closed
// shape of each type keep one from being read as another.
func TestSignedStatementIsNotReadAsAnotherKind(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	p, key, signer := cutDevice(t, 1)
	store := storagetest.NewMemory()
	workspace, scope := artifact.ID{1}, artifact.ID{2}
	repo, err := Initialize(ctx, store, workspace, scope, signer, p.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, p.Device, key.Identity)
	reader := Reader{Device: p.Device, Recipient: p.Recipient}
	plan := KeyPlan{Workspace: workspace, Scope: scope, Parents: []artifact.Digest{}, Readers: []Reader{reader}}

	frames := map[string][]byte{}
	sign := func(kind string, frame []byte, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		frames[kind] = frame
	}
	control, _, err := w.controls.Head.control.Sign(signer)
	sign(controlKind, control, err)
	commit, _, err := (&Commit{Workspace: workspace, Scope: scope, Payload: artifact.Digest{1}}).Sign(signer)
	sign(commitKind, commit, err)
	keys, _, err := plan.Rotate(signer)
	sign(keysKind, keys, err)
	grant, _, err := w.epoch.GrantHistory(repo.Genesis, reader, signer)
	sign(historyKind, grant, err)
	checkpoint, _, err := (&Checkpoint{Workspace: workspace, Scope: scope, Parents: []artifact.Digest{{1}}, Keys: artifact.Digest{1}, Baseline: artifact.Digest{1}, Inventory: artifact.Digest{1}}).Sign(signer)
	sign(checkpointKind, checkpoint, err)
	now := time.Unix(1_800_000_000, 0)
	request, _, err := Enroll(workspace, signer, p.Recipient, now)
	sign(enrollKind, request, err)

	public := signer.Public()
	readers := map[string]func(frame []byte, id artifact.Digest) error{
		controlKind: func(f []byte, id artifact.Digest) error { _, err := VerifyControl(ctx, f, id, id, nil); return err },
		commitKind: func(f []byte, id artifact.Digest) error {
			_, err := VerifyCommit(f, id, workspace, scope, public)
			return err
		},
		keysKind:       func(f []byte, id artifact.Digest) error { _, err := plan.Describe(f, id, public); return err },
		checkpointKind: func(f []byte, id artifact.Digest) error { _, err := VerifyCheckpoint(f, id, public); return err },
		historyKind: func(f []byte, id artifact.Digest) error {
			_, err := w.epoch.OpenHistory(f, id, repo.Genesis, p.Device, public, key.Identity)
			return err
		},
		enrollKind: func(f []byte, _ artifact.Digest) error {
			_, _, err := VerifyEnrollment(workspace, f, p.Device, now)
			return err
		},
	}
	for signedAs, frame := range frames {
		for readAs, read := range readers {
			if err := read(frame, sha512.Sum384(frame)); (err == nil) != (signedAs == readAs) {
				t.Errorf("%s read as %s: %v", signedAs, readAs, err)
			}
		}
	}
}
