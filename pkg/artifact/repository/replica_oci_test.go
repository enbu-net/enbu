package repository

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/oci"
	"github.com/google/go-containerregistry/pkg/registry"
	"oras.land/oras-go/v2/registry/remote/auth"
)

func TestOCIReplicaLocatesBlobsOnDemand(t *testing.T) {
	t.Parallel()
	replicaLocatesBlobsOnDemand(t, artifact.MaxInlineBytes+1, 2)
}

func TestOCIReplicaPrefetchesTwoChunks(t *testing.T) {
	t.Parallel()
	replicaLocatesBlobsOnDemand(t, chunkBytes+1, 3)
}

func TestOCIReplicaPrefetchesMultiChunkBlobs(t *testing.T) {
	t.Parallel()
	replicaLocatesBlobsOnDemand(t, 2*chunkBytes+1, 4)
}

func replicaLocatesBlobsOnDemand(t *testing.T, size int, wantLayers int32) {
	t.Helper()
	ctx := t.Context()
	var roots, layers atomic.Int32
	var paired atomic.Bool
	pair := make(chan struct{})
	distribution := registry.New()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet {
			switch {
			case strings.Contains(req.URL.Path, "/manifests/"):
				roots.Add(1)
			case strings.Contains(req.URL.Path, "/blobs/"):
				if layer := layers.Add(1); paired.Load() && layer >= 2 && layer <= 3 {
					// Layer one is the checked manifest. The two chunk GETs
					// must both arrive before either is allowed to finish.
					if layer == 3 {
						close(pair)
					}
					select {
					case <-pair:
					case <-req.Context().Done():
						return
					}
				}
			}
		}
		distribution.ServeHTTP(w, req)
	}))
	defer server.Close()
	host := server.Listener.Addr().String()
	backend, err := oci.New(host+"/test/replica", auth.StaticCredential(host, auth.EmptyCredential), true)
	if err != nil {
		t.Fatal(err)
	}
	open := func() storage.Store {
		store := storage.Operation(storage.MapErrors(backend, func(err error) error { return err }))
		if !storage.ArtifactGraph(store) || !storage.PrefersParallelReads(store) {
			t.Fatal("error mapping hid OCI capabilities")
		}
		return store
	}
	owner, key, signer := cutDevice(t, 0)
	repo, err := Initialize(ctx, open(), artifact.ID{1}, artifact.ID{2}, signer, owner.Recipient)
	if err != nil {
		t.Fatal(err)
	}
	w := cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	data := bytes.Repeat([]byte{9}, size)
	value := inline(nil)
	value.Material, err = w.Stage(ctx, repo.Store, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	commit, err := w.StageEdit(ctx, repo.Store, signer, []artifact.Change{edit(1, value), edit(2, inline([]byte("small")))})
	if err != nil {
		t.Fatal(err)
	}
	w = cutWorkspace(t, ctx, repo, owner.Device, key.Identity)
	raw, err := w.EncodeReplica()
	if err != nil || len(raw) == 0 {
		t.Fatal("missing replica", err)
	}
	// A fresh operation has no OCI descriptors from the writer or replay.
	fresh := &Repository{Genesis: repo.Genesis, Store: open()}
	roots.Store(0)
	layers.Store(0)
	restored, pending, err := fresh.Load(ctx, w.controls, w.epoch, LoadOptions{Replica: raw, Verified: w.Proofs()})
	if err != nil || len(pending) != 0 {
		t.Fatal(pending, err)
	}
	read := func(id byte, want []byte) {
		t.Helper()
		var out bytes.Buffer
		readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		v := artifact.Version{Commit: commit, Artifact: artifact.ID{id}}
		if err := restored.Read(readCtx, v, &out); err != nil || !bytes.Equal(out.Bytes(), want) {
			t.Fatalf("reading %d: got %d bytes, %v", id, out.Len(), err)
		}
	}
	read(2, []byte("small"))
	if roots.Load() != 0 || layers.Load() != 0 {
		t.Fatal("restoring inline values fetched accepted records")
	}
	paired.Store(wantLayers == 3)
	read(1, data)
	paired.Store(false)
	// One OCI page points to the encrypted manifest and its chunks.
	// Neither the accepted Commit nor Changes should have been fetched.
	if roots.Load() != 1 || layers.Load() != wantLayers {
		t.Fatalf("fetched %d OCI pages and %d layers", roots.Load(), layers.Load())
	}
	read(1, data)
	if roots.Load() != 1 {
		t.Fatal("lost the operation's layer index")
	}
}
