package simulation

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func assertDeviceUnlocked(t *testing.T, a *app.App, loc app.ArtifactLocation) {
	t.Helper()
	path := filepath.Join(a.DataDir, "artifacts", loc.Workspace, loc.Genesis, loc.Scope, "operation.lock")
	lock, err := fsutil.LockExisting(path, false)
	if err != nil {
		t.Fatal("held the device lock across I/O", err)
	}
	artifactOK(t, lock.Close())
}

// Interleave two operations on the very same device. A late acknowledgement
// must not overwrite the mapping added while its Commit was in flight.
func TestArtifactConcurrentLocalTrackAndPush(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	a := artifactSimulationApp(t, backend)
	a.RepositoryDir = t.TempDir()
	loc, err := a.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	for _, p := range []string{"first", "second"} {
		artifactWrite(t, a, p, []byte(p))
	}
	artifactOK(t, a.TrackArtifactPath(ctx, loc, "first"))
	a.Storage = storagetest.Wrap(backend, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind == storage.ArtifactCommit {
				assertDeviceUnlocked(t, a, loc)
				artifactOK(t, a.TrackArtifactPath(ctx, loc, "second"))
			}
			return next.Publish(ctx, o)
		},
	})
	sent, err := a.ArtifactPush(ctx, loc)
	if !errors.Is(err, artifact.ErrConflict) || sent.Outbox == "" {
		t.Fatal("stale write was not deferred", err)
	}
	a.Storage = backend
	view, err := a.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(view.Outbox) != 1 || len(view.Files) != 2 {
		t.Fatal("lost a queued commit or the concurrent mapping")
	}
	retry, err := a.ArtifactPush(ctx, loc)
	artifactOK(t, err)
	if retry.Commit != sent.Commit {
		t.Fatal("changed the signed commit on restart")
	}
	_, err = a.ArtifactPush(ctx, loc)
	artifactOK(t, err)
	view, err = a.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(view.Artifacts) != 2 || len(view.Outbox) != 0 {
		t.Fatal("incomplete retry")
	}
}

type draftReader struct {
	start  func()
	source io.Reader
}

func (r *draftReader) Read(b []byte) (int, error) {
	if r.start != nil {
		r.start()
		r.start = nil
	}
	return r.source.Read(b)
}

func TestArtifactInProgressDraftIsPrivate(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := artifactSimulationApp(t, storagetest.NewMemory())
	loc, err := a.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	inputs := artifactInputs()
	inputs[0].Source = &draftReader{source: bytes.NewReader(bytes.Repeat([]byte{7}, 40000)), start: func() {
		assertDeviceUnlocked(t, a, loc)
		view, err := a.ArtifactQuery(ctx, loc)
		artifactOK(t, err)
		if len(view.Outbox) != 0 {
			t.Fatal("partial edit was visible")
		}
	}}
	queued, err := a.ArtifactQueue(ctx, loc, inputs)
	artifactOK(t, err)
	_, err = a.ArtifactRetry(ctx, loc, queued.Outbox)
	artifactOK(t, err)
}

func TestArtifactPullRechecksDeviceAtInstall(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	a := artifactSimulationApp(t, backend)
	a.RepositoryDir = t.TempDir()
	loc, err := a.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	const path = "data.bin"
	payload := bytes.Repeat([]byte{7}, artifact.MaxMergeBytes+1)
	edits := []app.ArtifactInput{{ID: artifact.ID{1}, Metadata: artifactMetadata(path), Source: bytes.NewReader(payload)}}
	_, err = a.ArtifactApply(ctx, loc, edits)
	artifactOK(t, err)
	artifactWrite(t, a, "added", []byte("new"))
	changed := false
	a.Storage = storagetest.Wrap(backend, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, k storage.Kind, scope string, id digest.Digest) ([]byte, error) {
			if !changed && k == storage.ArtifactChunk {
				assertDeviceUnlocked(t, a, loc)
				changed = true
				artifactOK(t, a.TrackArtifactPath(ctx, loc, "added"))
			}
			return next.FetchHead(ctx, k, scope, id)
		},
	})
	_, err = a.ArtifactPull(ctx, loc, []string{path})
	if !changed || !errors.Is(err, artifact.ErrConflict) {
		t.Fatal("installed a stale view", err)
	}
	if _, err := os.Stat(filepath.Join(a.RepositoryDir, path)); !os.IsNotExist(err) {
		t.Fatal("wrote before checking generation", err)
	}
}

func TestArtifactAbandonedDraftIsReaped(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := artifactSimulationApp(t, storagetest.NewMemory())
	loc, err := a.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	dir := filepath.Join(a.DataDir, "artifacts", loc.Workspace, loc.Genesis, loc.Scope, "outbox", ".draft-00000000000000000000000000000000")
	artifactOK(t, os.MkdirAll(dir, 0700))
	artifactOK(t, os.WriteFile(filepath.Join(dir, "active.lock"), nil, 0600))
	_, err = a.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if _, err = os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("abandoned draft retained", err)
	}
}
