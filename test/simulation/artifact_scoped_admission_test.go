package simulation

import (
	"context"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactScopedAdmissionResumesOnlyTheReviewedRole(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	admin, joiner := artifactSimulationApp(t, backend), artifactSimulationApp(t, backend)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	req, err := joiner.ArtifactRequestDocument(ctx, loc)
	artifactOK(t, err)
	admin.Storage = storagetest.Wrap(backend, storagetest.Hooks{
		Publish: func(ctx context.Context, next storage.Store, o storage.Object) error {
			if o.Kind == storage.ArtifactControl {
				return ErrOffline
			}
			return next.Publish(ctx, o)
		},
	})
	role := repository.ScopedViewerRole
	staged, err := admin.AdmitScopedArtifactRequest(ctx, loc, req.Request, req.Device, loc.Scope, role)
	if !errors.Is(err, ErrOffline) {
		t.Fatalf("expected the admission to stop before publishing: %v", err)
	}
	admin.Storage = backend
	before, err := admin.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if before.Control != loc.Genesis {
		t.Fatal("a role was activated before the new Control was published")
	}
	_, err = admin.AdmitScopedArtifactRequest(ctx, loc, req.Request, req.Device, loc.Scope, repository.ScopedEditorRole)
	if !errors.Is(err, artifact.ErrConflict) {
		t.Fatalf("changing the role of a staged approval should require a new review: %v", err)
	}
	accepted, err := admin.AdmitScopedArtifactRequest(ctx, loc, req.Request, req.Device, loc.Scope, role)
	artifactOK(t, err)
	if accepted != staged {
		t.Fatal("the same approval must reuse the staged Control")
	}
	view, err := joiner.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if artifactDigest(t, view.Control) != staged {
		t.Fatal("the joiner did not open the reviewed Control")
	}
}
