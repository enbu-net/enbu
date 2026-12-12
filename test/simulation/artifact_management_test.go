package simulation

import (
	"context"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactResumeAdmission(t *testing.T) {
	t.Parallel()
	for _, after := range []bool{false, true} {
		name := "before"
		if after {
			name = "after"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			resumeAdmission(t, after)
		})
	}
}

func resumeAdmission(t *testing.T, after bool) {
	t.Helper()
	ctx := t.Context()
	store := storagetest.NewMemory()
	admin, peer := artifactSimulationApp(t, store), artifactSimulationApp(t, store)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	req, err := peer.ArtifactRequestDocument(ctx, loc)
	artifactOK(t, err)
	admin.Storage = storagetest.Wrap(store, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind != storage.ArtifactControl {
				return next.Publish(ctx, o)
			}
			assertDeviceUnlocked(t, admin, loc)
			if after {
				artifactOK(t, next.Publish(ctx, o))
			}
			return ErrOffline
		},
	})
	target, err := admin.AdmitArtifactRequest(ctx, loc, req.Request, req.Device)
	if !errors.Is(err, ErrOffline) {
		t.Fatal("missing interrupted Control", err)
	}
	restart := &app.App{Identities: admin.Identities, Storage: store, DataDir: admin.DataDir}
	view, err := restart.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(view.Outbox) != 0 || artifactDigest(t, view.Management) != target {
		t.Fatal("management publication mixed with data edits")
	}
	if err := restart.RetryArtifactControl(ctx, loc, loc.Genesis); !errors.Is(err, artifact.ErrConflict) {
		t.Fatal("accepted wrong confirmation", err)
	}
	if after {
		id, err := restart.AdmitArtifactRequest(ctx, loc, req.Request, req.Device)
		artifactOK(t, err)
		if id != target {
			t.Fatal("duplicate admission")
		}
	} else {
		artifactOK(t, restart.RetryArtifactControl(ctx, loc, view.Management))
	}
	member, err := peer.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if member.Control != view.Management {
		t.Fatal("could not open the acknowledged membership")
	}
}
