package repository

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/oci"
	"github.com/google/go-containerregistry/pkg/registry"
	"oras.land/oras-go/v2/registry/remote/auth"
)

func historyFixture(tb testing.TB, store storage.Store, count int) (*Workspace, artifact.ID, artifact.Digest, agefile.Identity) {
	tb.Helper()
	ctx := tb.Context()
	key, err := age.GenerateKeyPair()
	if err != nil {
		tb.Fatal(err)
	}
	signer, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = signer.Close() })
	owner, err := NewPrincipal(signer.Public(), key.PublicKey)
	if err != nil {
		tb.Fatal(err)
	}
	id := artifact.ID{7}
	repo, err := Initialize(ctx, store, artifact.ID{1}, artifact.ID{2}, signer, owner.Recipient)
	if err != nil {
		tb.Fatal(err)
	}
	w := openHistoryFixture(tb, ctx, repo, owner.Device, key.Identity)
	var prior []artifact.Version
	for i := range count {
		change := edit(id[0], inline([]byte{byte(i)}))
		change.Observed = append(change.Observed, prior...)
		commit, err := w.StageEdit(ctx, store, signer, []artifact.Change{change})
		if err != nil {
			tb.Fatal(err)
		}
		prior = []artifact.Version{{Artifact: id, Commit: commit}}
		w = openHistoryFixture(tb, ctx, repo, owner.Device, key.Identity)
	}
	return w, id, owner.Device, key.Identity
}

func openHistoryFixture(tb testing.TB, ctx context.Context, repo *Repository, device artifact.Digest, identity agefile.Identity) *Workspace {
	tb.Helper()
	controls, err := repo.OpenControls(ctx, artifact.Digest{})
	if err != nil {
		tb.Fatal(err)
	}
	e, err := repo.OpenEpoch(ctx, controls, artifact.ID{2}, device, identity)
	if err != nil {
		tb.Fatal(err)
	}
	w, pending, err := repo.OpenWorkspace(ctx, controls, e)
	if err != nil || len(pending) != 0 {
		tb.Fatal(pending, err)
	}
	return w
}

func BenchmarkHistoryRemoteHeaderPrefetch(b *testing.B) {
	var delayed atomic.Bool
	var requests, active, peak atomic.Int32
	distribution := registry.New(registry.Logger(log.New(io.Discard, "", 0)))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if delayed.Load() && req.Method == http.MethodGet {
			requests.Add(1)
			n := active.Add(1)
			defer active.Add(-1)
			for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
			}
			timer := time.NewTimer(20 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-req.Context().Done():
				return
			case <-timer.C:
			}
		}
		distribution.ServeHTTP(w, req)
	}))
	defer server.Close()
	host := server.Listener.Addr().String()
	store, err := oci.New(host+"/test/history", auth.StaticCredential(host, auth.EmptyCredential), true)
	if err != nil {
		b.Fatal(err)
	}
	w, id, device, identity := historyFixture(b, storage.Operation(store), 8)
	want, err := w.history(b.Context(), id, device, identity, false)
	if err != nil || len(want) != 8 {
		b.Fatal(want, err)
	}
	delayed.Store(true)
	var serial int32
	for _, mode := range []struct {
		name     string
		parallel bool
	}{{"serial", false}, {"parallel", true}} {
		b.Run(mode.name, func(b *testing.B) {
			requests.Store(0)
			peak.Store(0)
			for b.Loop() {
				got, err := w.history(b.Context(), id, device, identity, mode.parallel)
				if err != nil || !slices.Equal(got, want) {
					b.Fatal(got, err)
				}
			}
			per := requests.Load() / int32(b.N)
			b.ReportMetric(float64(per), "GET/op")
			b.ReportMetric(float64(peak.Load()), "peak-GET")
			if !mode.parallel {
				serial = per
			} else if (serial != 0 && per != serial) || peak.Load() != 2 {
				b.Fatal(per, serial, peak.Load())
			}
		})
	}
}
