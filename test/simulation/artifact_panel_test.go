package simulation

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactPanelAcrossCut(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	admin, peer := artifactSimulationApp(t, backend), artifactSimulationApp(t, backend)
	admin.RepositoryDir, peer.RepositoryDir = t.TempDir(), t.TempDir()
	loc, err := admin.InitArtifactRepository(ctx, filepath.Join(admin.RepositoryDir, app.ArtifactDescriptor), artifactFixtureURL)
	artifactOK(t, err)
	req, err := peer.ArtifactRequestDocument(ctx, loc)
	artifactOK(t, err)
	review, err := admin.InspectArtifactEnrollment(loc, req.Request)
	artifactOK(t, err)
	if review != req.Review || review.ComparisonCode == "" {
		t.Fatalf("request review did not match the verified request: %+v", review)
	}
	_, err = admin.AdmitArtifactRequest(ctx, loc, req.Request, req.Device)
	artifactOK(t, err)
	descriptor, err := json.Marshal(loc)
	artifactOK(t, err)
	artifactWrite(t, peer, app.ArtifactDescriptor, descriptor)
	opened, err := peer.ArtifactLocation()
	artifactOK(t, err)
	if opened != loc {
		t.Fatal("opened a different descriptor")
	}
	const path = "tracked.txt"
	artifactWrite(t, admin, path, []byte("local"))
	artifactOK(t, admin.TrackArtifactPath(ctx, loc, path))
	before, err := admin.ArtifactPanel(ctx, loc)
	artifactOK(t, err)
	if len(before.Files) != 1 {
		t.Fatal("missing local addition")
	}
	_, err = admin.ArtifactPush(ctx, loc)
	artifactOK(t, err)
	row := before.Files[0]
	if err := admin.RemoveArtifactPath(ctx, loc, row.ID, path, row.Base); err == nil {
		t.Fatal("stale removal succeeded")
	}
	artifactOK(t, peer.CheckoutArtifactPath(ctx, opened, row.ID, "copy"))
	screen, err := peer.ArtifactScreen(ctx, opened)
	artifactOK(t, err)
	if len(screen.Files) != 1 || screen.Files[0].Path != "copy" {
		t.Fatal("lost checkout mapping")
	}
	row = screen.Files[0]
	artifactOK(t, peer.RemoveArtifactPath(ctx, opened, row.ID, row.Path, row.Base))
	data, err := os.ReadFile(filepath.Join(peer.RepositoryDir, row.Path))
	if err != nil || string(data) != "local" {
		t.Fatal("lost local copy", err)
	}
	edit, err := peer.ArtifactQueue(ctx, loc, artifactInputs())
	artifactOK(t, err)
	_, err = admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	pending, err := peer.ArtifactScreen(ctx, loc)
	artifactOK(t, err)
	if len(pending.Recovery) != 1 || pending.Recovery[0] != edit.Commit {
		t.Fatal("recovery absent from panel")
	}
	artifactOK(t, peer.RecoverArtifactCommit(ctx, loc, edit.Commit))
	after, err := peer.ArtifactPanel(ctx, loc)
	artifactOK(t, err)
	if len(after.Recovery) != 0 || after.Outbox != 0 {
		t.Fatal("reviewed work was not acknowledged")
	}
}
