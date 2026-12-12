package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/enbu-net/enbu/desktop"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactPublicationSurvivesRPCDisconnect(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"before publication", "after publication"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			a := newTestApp(t)
			store := storagetest.NewMemory()
			a.Storage = store
			core := desktop.NewService(a)
			if _, err := core.SelectRepository(dir); err != nil {
				t.Fatal(err)
			}
			if err := core.InitArtifact(dir, "s3://rpc"); err != nil {
				t.Fatal(err)
			}
			repo, err := core.GetRepoStatus()
			if err != nil || repo.Artifact == "" {
				t.Fatal(repo, err)
			}
			const filename = "secret.txt"
			if err := os.WriteFile(filepath.Join(dir, filename), []byte("private-canary"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := core.TrackArtifact(dir, repo.Artifact, filename); err != nil {
				t.Fatal(err)
			}
			entered := make(chan struct{})
			a.Storage = storagetest.Wrap(store, storagetest.Hooks{Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
				if o.Kind != storage.ArtifactCommit {
					return next.Publish(ctx, o)
				}
				if stage == "after publication" {
					if err := next.Publish(ctx, o); err != nil {
						return err
					}
				}
				close(entered)
				<-ctx.Done()
				return ctx.Err()
			}})
			disconnectPublication(t, core, dir, repo.Artifact, entered)
			a.Storage = store
			again := desktop.NewService(a)
			if err := again.PushArtifacts(dir, repo.Artifact); err != nil {
				t.Fatal(err)
			}
			ids, err := store.Discover(t.Context(), storage.ArtifactCommit)
			if err != nil || len(ids) != 1 {
				t.Fatal(ids, err)
			}
			panel, err := again.GetArtifacts(dir, repo.Artifact)
			if err != nil || len(panel.Files) != 1 || panel.Files[0].Versions != 1 || panel.Outbox != 0 {
				t.Fatal(panel, err)
			}
		})
	}
}

func disconnectPublication(t *testing.T, core *desktop.Service, dir, selection string, entered <-chan struct{}) {
	t.Helper()
	ctx, stop := context.WithTimeout(t.Context(), time.Minute)
	defer stop()
	reader, writer := io.Pipe()
	defer writer.Close()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- NewServer(core).Serve(ctx, reader, &out) }()
	err := json.NewEncoder(writer).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "PushArtifacts", "params": []string{dir, selection}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if bytes.Contains(out.Bytes(), []byte("private-canary")) {
		t.Fatal("file content reached RPC response")
	}
}
