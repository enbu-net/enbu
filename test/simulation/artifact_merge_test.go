package simulation

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactReadViewIsNotAResolution(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := artifactSimulationApp(t, storagetest.NewMemory())
	loc, err := a.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	id := artifact.ID{1}
	meta := artifactMetadata("settings")
	meta.Mode = artifact.Dotenv
	write := func(data string, parents ...artifact.Version) artifact.Version {
		t.Helper()
		edit := app.ArtifactInput{ID: id, Metadata: meta, Observed: parents, Source: bytes.NewBufferString(data)}
		published, err := a.ArtifactApply(ctx, loc, []app.ArtifactInput{edit})
		artifactOK(t, err)
		return artifact.Version{Artifact: id, Commit: artifactDigest(t, published.Commit)}
	}
	base := write("A=1\nB=1\n")
	write("A=2\nB=1\n", base)
	write("A=1\nB=3\n", base)
	var dst bytes.Buffer
	artifactOK(t, a.ArtifactExportView(ctx, loc, id, &dst))
	if dst.String() != "A=2\nB=3\n" {
		t.Fatal("wrong derived content")
	}
	run, err := a.ArtifactRunEnvironment(ctx, loc, "settings")
	artifactOK(t, err)
	if run.Variables["A"] != "2" || run.Variables["B"] != "3" {
		t.Fatal("run disagreed with export")
	}
	view, err := a.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(view.Artifacts[0].Candidates) != 2 {
		t.Fatal("read published a resolution")
	}
	write("A=4\nB=1\n", base)
	dst.Reset()
	if err := a.ArtifactExportView(ctx, loc, id, &dst); !errors.Is(err, artifact.ErrConflict) || dst.Len() != 0 {
		t.Fatal("wide fork must require review", err)
	}
}

func TestArtifactDirtyBaseSurvivesPrune(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	admin, editor := artifactSimulationApp(t, backend), artifactSimulationApp(t, backend)
	editor.RepositoryDir = t.TempDir()
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	enrollArtifactActor(t, admin, editor, loc)
	id := artifact.ID{1}
	meta := artifactMetadata("settings")
	meta.Mode = artifact.Dotenv
	write := func(content string, observed ...artifact.Version) artifact.Version {
		t.Helper()
		result, err := admin.ArtifactApply(ctx, loc, []app.ArtifactInput{{ID: id, Observed: observed, Metadata: meta, Source: bytes.NewBufferString(content)}})
		artifactOK(t, err)
		return artifact.Version{Artifact: id, Commit: artifactDigest(t, result.Commit)}
	}
	base := write("A=1\nB=1\n")
	_, err = editor.ArtifactPull(ctx, loc, []string{"settings"})
	artifactOK(t, err)
	artifactWrite(t, editor, "settings", []byte("A=2\nB=1\n"))
	write("A=1\nB=3\n", base)
	cut, err := admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	_, err = admin.ArtifactPrune(ctx, loc, cut)
	artifactOK(t, err)
	_, err = editor.ArtifactPush(ctx, loc)
	artifactOK(t, err)
	var dst bytes.Buffer
	artifactOK(t, editor.ArtifactExportView(ctx, loc, id, &dst))
	if dst.String() != "A=2\nB=3\n" {
		t.Fatal("lost the original merge base")
	}
}
