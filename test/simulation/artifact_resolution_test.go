package simulation

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactResolutionRequiresFreshReview(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := artifactSimulationApp(t, storagetest.NewMemory())
	a.RepositoryDir = t.TempDir()
	loc, err := a.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	id := artifact.ID{1}
	meta := artifactMetadata("settings")
	write := func(body []byte, parent ...artifact.Version) string {
		t.Helper()
		in := app.ArtifactInput{ID: id, Metadata: meta, Observed: parent}
		if body != nil {
			in.Source = bytes.NewReader(body)
		}
		result, err := a.ArtifactApply(ctx, loc, []app.ArtifactInput{in})
		artifactOK(t, err)
		return result.Commit
	}
	base := artifact.Version{Artifact: id, Commit: artifactDigest(t, write([]byte("original")))}
	body := bytes.Repeat([]byte("selected"), 8192)
	first, second := write(body, base), write(nil, base)
	panel, err := a.ArtifactPanel(ctx, loc)
	artifactOK(t, err)
	item := panel.Files[0].ID
	third := write([]byte("new arrival"), base)
	for _, reviewed := range [][]string{{first, second}, {first, first, second}, {second, third}} {
		err := a.ResolveArtifactCandidate(ctx, loc, item, first, reviewed)
		if !errors.Is(err, artifact.ErrConflict) {
			t.Fatal("incomplete or stale review", err)
		}
	}
	panel, err = a.ArtifactPanel(ctx, loc)
	artifactOK(t, err)
	if panel.Outbox != 0 || len(panel.Files[0].Candidates) != 3 {
		t.Fatal("failed review changed the register or queued a resolution")
	}
	artifactOK(t, a.ResolveArtifactCandidate(ctx, loc, item, first, []string{third, second, first}))
	cut, err := a.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	_, err = a.ArtifactPrune(ctx, loc, cut)
	artifactOK(t, err)
	var dst bytes.Buffer
	artifactOK(t, a.ArtifactExportView(ctx, loc, id, &dst))
	if !bytes.Equal(dst.Bytes(), body) {
		t.Fatal("selected version depended on retired data")
	}
}

func TestArtifactResolveAsDeletion(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a := artifactSimulationApp(t, storagetest.NewMemory())
	a.RepositoryDir = t.TempDir()
	loc, err := a.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	meta := artifactMetadata("settings")
	in := app.ArtifactInput{ID: artifact.ID{1}, Metadata: meta, Source: bytes.NewBufferString("initial")}
	published, err := a.ArtifactApply(ctx, loc, []app.ArtifactInput{in})
	artifactOK(t, err)
	in.Observed = []artifact.Version{{Artifact: in.ID, Commit: artifactDigest(t, published.Commit)}}
	in.Source = nil
	removed, err := a.ArtifactApply(ctx, loc, []app.ArtifactInput{in})
	artifactOK(t, err)
	in.Source = bytes.NewBufferString("changed")
	edited, err := a.ArtifactApply(ctx, loc, []app.ArtifactInput{in})
	artifactOK(t, err)
	panel, err := a.ArtifactPanel(ctx, loc)
	artifactOK(t, err)
	artifactOK(t, a.ResolveArtifactCandidate(ctx, loc, panel.Files[0].ID, removed.Commit, []string{removed.Commit, edited.Commit}))
	view, err := a.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(view.Artifacts) != 1 || len(view.Artifacts[0].Candidates) != 1 || view.Artifacts[0].Candidates[0].Metadata != nil {
		t.Fatal("selected deletion was not preserved")
	}
}
