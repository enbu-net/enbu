package repository

import (
	"encoding/binary"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/oci"
	"github.com/google/go-containerregistry/pkg/registry"
	"oras.land/oras-go/v2/registry/remote/auth"
)

func BenchmarkCheckpointReadCutPrefetch(b *testing.B) {
	for _, count := range []int{8 * pageWidth, 64 * pageWidth} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			benchmarkCheckpointReadCutPrefetch(b, count)
		})
	}
}

func benchmarkCheckpointReadCutPrefetch(b *testing.B, count int) {
	b.Helper()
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
	store, err := oci.New(host+"/test/pages", auth.StaticCredential(host, auth.EmptyCredential), true)
	if err != nil {
		b.Fatal(err)
	}
	keys, err := age.GenerateKeyPair()
	if err != nil {
		b.Fatal(err)
	}
	e := &Epoch{Workspace: artifact.ID{1}, Scope: artifact.ID{2}, Keys: artifact.Digest{3}, Identity: keys.Identity, Recipient: keys.PublicKey}
	// A valid register with one Artifact and a chain of accepted edits.
	// PrepareCut persists its real receipt and candidate pages.
	var register artifact.Register
	var last artifact.Version
	value := inline([]byte("current"))
	for i := range count {
		var commit artifact.Digest
		binary.BigEndian.PutUint32(commit[:], uint32(i+1))
		change := edit(7, nil)
		if i == count-1 {
			change.Value = value
		}
		if i > 0 {
			change.Observed = append(change.Observed, last)
		}
		changes := &artifact.Changes{Kind: artifact.ChangesKind, Edits: []artifact.Change{change}}
		if err := register.ApplyVerified(commit, changes); err != nil {
			b.Fatal(err)
		}
		last = artifact.Version{Artifact: change.Artifact, Commit: commit}
	}
	candidates := []artifact.Candidate{{Version: last, Value: value}}
	checkpoint := Checkpoint{Parents: []artifact.Digest{{1}}}
	if err := e.PrepareCut(b.Context(), store, &checkpoint, register.Receipts(), candidates); err != nil {
		b.Fatal(err)
	}
	signer, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		b.Fatal(err)
	}
	defer signer.Close()
	frame, checkpointID, err := checkpoint.Sign(signer)
	if err != nil {
		b.Fatal(err)
	}
	if err := store.Publish(b.Context(), storage.Object{Kind: storage.ArtifactCheckpoint, Rev: address(checkpointID), Head: frame}); err != nil {
		b.Fatal(err)
	}
	// The OCI graph anchors pages and checkpoints under a signed Control.
	// This fixture benchmarks a complete ReadCut, not opening the Control ancestry.
	principal, err := NewPrincipal(signer.Public(), keys.PublicKey)
	if err != nil {
		b.Fatal(err)
	}
	control := Control{Workspace: e.Workspace, Parents: checkpoint.Parents, Members: []Principal{principal}, Policy: policy.DefaultSource(), Bindings: []Binding{{Device: principal.Device, Role: "admin"}}, Spaces: []Space{{Scope: e.Scope, Labels: map[string]string{}, Keys: e.Keys, Checkpoint: &checkpointID}}, Grants: []artifact.Digest{}}
	wire, controlID, err := control.Sign(signer)
	if err != nil {
		b.Fatal(err)
	}
	if err := store.Publish(b.Context(), storage.Object{Kind: storage.ArtifactControl, Rev: address(controlID), Head: wire}); err != nil {
		b.Fatal(err)
	}
	var serial int32
	for _, mode := range []struct {
		name     string
		parallel bool
	}{{"serial", false}, {"parallel", true}} {
		b.Run(mode.name, func(b *testing.B) {
			delayed.Store(false)
			readStore := storage.Operation(store)
			if err := storage.IndexArtifactRoot(b.Context(), readStore, storage.ArtifactControl, address(controlID)); err != nil {
				b.Fatal(err)
			}
			requests.Store(0)
			peak.Store(0)
			delayed.Store(true)
			probe := &historyProbeStore{Store: readStore, kind: storage.ArtifactInventory, parallel: mode.parallel}
			for b.Loop() {
				got, items, pending, err := e.ReadCut(b.Context(), probe, &checkpoint, &artifact.Register{})
				if err != nil || len(pending) != 0 || got.ReceiptCount() != count || !slices.Equal(got.Heads(last.Artifact), []artifact.Version{last}) ||
					len(items) != 1 || items[0].Version != last || items[0].Value == nil || items[0].Value.Material.Identity() != value.Material.Identity() {
					b.Fatal(items, pending, err)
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
