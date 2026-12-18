package simulation

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestDotenvWorkingCopyEditUsesOrdinaryPublication(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := artifactSimulationApp(t, storagetest.NewMemory())
	a.RepositoryDir = t.TempDir()
	loc, err := a.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	path := filepath.Join(a.RepositoryDir, ".env")
	artifactOK(t, os.WriteFile(path, []byte("# fixture\nCOLOR=blue\n"), 0o600))
	artifactOK(t, a.TrackDotenvArtifactPath(ctx, loc, ".env"))
	view, err := a.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(view.Files) != 1 {
		t.Fatalf("expected one local mapping, got %d", len(view.Files))
	}
	id := hex.EncodeToString(view.Files[0].ID[:])
	document, err := a.ReadArtifactDotenv(ctx, loc, id, ".env")
	artifactOK(t, err)
	if len(document.Entries) != 1 {
		t.Fatalf("expected one variable, got %d", len(document.Entries))
	}
	document.Entries[0].Value = "red"
	proposal, err := a.SaveArtifactDotenv(ctx, loc, id, ".env", document.Revision, document.Entries)
	artifactOK(t, err)
	candidate, err := os.ReadFile(filepath.Join(a.RepositoryDir, proposal.Path))
	artifactOK(t, err)
	artifactOK(t, os.WriteFile(path, candidate, 0o600)) // Simulate the user applying their proposal.
	_, err = a.ArtifactPush(ctx, loc)
	artifactOK(t, err)
}
