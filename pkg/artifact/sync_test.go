package artifact

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

var errUnknown = errors.New("reply lost")

type lostReply struct{ storage.Store }

func (s lostReply) Publish(ctx context.Context, o storage.Object) error {
	if err := s.Store.Publish(ctx, o); err != nil {
		return err
	}
	if o.Kind == storage.ArtifactCommit {
		return errUnknown
	}
	return nil
}

func TestPublication(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e := testEpoch(t)
	s := storagetest.NewMemory()
	signer, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	defer signer.Close()
	blob, err := e.StoreBlob(ctx, s, bytes.NewReader([]byte("certificate bytes")))
	if err != nil {
		t.Fatal(err)
	}
	external := inline(nil)
	external.Material = Material{Blob: blob}
	changes := changes(edit(1, inline([]byte("inline material"))), edit(2, external))
	control := Digest{42}
	pub, err := e.Prepare(ctx, s, control, signer, changes)
	if err != nil {
		t.Fatal(err)
	}
	id, err := pub.Publish(ctx, lostReply{s})
	if !errors.Is(err, errUnknown) {
		t.Fatal(err)
	}
	retry, err := pub.Publish(ctx, s)
	if err != nil || retry != id {
		t.Fatal("retry", err)
	}
	commits, err := s.Discover(ctx, storage.ArtifactCommit, "")
	if err != nil || len(commits) != 1 {
		t.Fatal(commits, err)
	}
	var r Register
	if _, err := e.Accept(ctx, s, &r, id, Digest{}, signer.Public()); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	got, err := e.Accept(ctx, s, &r, id, control, signer.Public())
	if err != nil || !bytes.Equal(*got.Edits[0].Value.Material.Inline, []byte("inline material")) {
		t.Fatal("accept", err)
	}
	if err := s.Delete(ctx, storage.ArtifactManifest, "", address(blob.Manifest)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Inspect(ctx, s, id, control, signer.Public()); err != nil {
		t.Fatalf("metadata required material: %v", err)
	}
	var fresh Register
	if _, err := e.Accept(ctx, s, &fresh, id, control, signer.Public()); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(err)
	}
	if len(fresh.Heads(ID{1})) != 0 {
		t.Fatal("partial Commit became visible")
	}
	if _, err := e.Prepare(ctx, s, control, signer, changes); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(err)
	}
}
