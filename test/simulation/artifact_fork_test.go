package simulation

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

// Two processes using the founder identity observe the same roster, then
// independently approve a reader. Each publishes a different Keys and cut.
func TestArtifactResolveConcurrentAdmissions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	remote := &beforeCut{Store: backend}
	admin := artifactSimulationApp(t, remote)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	other := &app.App{DataDir: t.TempDir(), Identities: admin.Identities, Storage: backend}
	seed, err := admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	left, right := artifactSimulationApp(t, backend), artifactSimulationApp(t, backend)
	remote.action = func() error {
		enrollArtifactActor(t, other, right, loc)
		return nil
	}
	e, err := left.ArtifactEnroll(ctx, loc)
	artifactOK(t, err)
	if _, err := admin.ArtifactAdmit(ctx, loc, e.Request, artifactDigest(t, e.Device)); !errors.Is(err, artifact.ErrControlFork) {
		t.Fatal("accepted an unconfirmed branch", err)
	}
	if _, err := admin.ArtifactQuery(ctx, loc); !errors.Is(err, artifact.ErrControlFork) {
		t.Fatal("expected fork", err)
	}
	branches, err := admin.ArtifactBranches(ctx, loc)
	artifactOK(t, err)
	if len(branches) != 2 {
		t.Fatalf("got %d control heads", len(branches))
	}
	heads := []artifact.Digest{artifactDigest(t, branches[0].Head), artifactDigest(t, branches[1].Head)}
	if _, err := admin.ArtifactResolveControl(ctx, loc, heads[0], heads[:1]); !errors.Is(err, artifact.ErrControlFork) {
		t.Fatal("resolved without complete review", err)
	}
	screen, err := admin.ArtifactScreen(ctx, loc)
	artifactOK(t, err)
	if len(screen.Branches) != 2 || len(screen.Files) != 0 {
		t.Fatal("screen chose a branch before review")
	}
	reviewed := []string{screen.Branches[0].Head, screen.Branches[1].Head}
	artifactOK(t, admin.ResolveArtifactBranches(ctx, loc, reviewed[0], reviewed))
	view, err := other.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(view.Artifacts) != 2 {
		t.Fatal("lost data at join")
	}
	assertArtifactPair(t, view, seed.Commit)
}
