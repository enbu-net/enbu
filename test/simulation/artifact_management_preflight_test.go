package simulation

import (
	"context"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestArtifactResumeWaitsForStagedControl(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	admin, peer := artifactSimulationApp(t, store), artifactSimulationApp(t, store)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	req, err := peer.ArtifactRequestDocument(ctx, loc)
	artifactOK(t, err)
	admin.Storage = storagetest.Wrap(store, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind == storage.ArtifactControl {
				return ErrOffline
			}
			return next.Publish(ctx, o)
		},
	})
	target, err := admin.AdmitArtifactRequest(ctx, loc, req.Request, req.Device)
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("expected the ordinary draft to remain pending: %v", err)
	}
	file := stagedControlFile(t, admin.DataDir, target)
	delayed := file + ".unavailable"
	artifactOK(t, os.Rename(file, delayed))

	var sent int
	tracked := storagetest.Wrap(store, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			sent++
			return next.Publish(ctx, o)
		},
	})
	restart := &app.App{Identities: admin.Identities, Storage: tracked, DataDir: admin.DataDir}
	root := hex.EncodeToString(target[:])
	if err := restart.RetryArtifactControl(ctx, loc, root); !errors.Is(err, storage.ErrNotFound) || sent != 0 {
		t.Fatalf("retry without its staged root: sent=%d, err=%v", sent, err)
	}

	artifactOK(t, os.Rename(delayed, file))
	artifactOK(t, restart.RetryArtifactControl(ctx, loc, root))
	member, err := peer.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if member.Control != root {
		t.Fatal("retry did not accept the same staged Control")
	}
}

func stagedControlFile(t *testing.T, dir string, target artifact.Digest) string {
	t.Helper()
	rev := digest.NewDigestFromEncoded(digest.SHA384, hex.EncodeToString(target[:]))
	name, err := storage.Name(storage.ArtifactControl, rev)
	artifactOK(t, err)
	var matches []string
	artifactOK(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && entry.Name() == name {
			matches = append(matches, path)
		}
		return err
	}))
	if len(matches) != 1 {
		t.Fatalf("expected a single staged Control, found %d", len(matches))
	}
	return matches[0]
}
