package simulation

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactHistoryListTracksGrantsAndPrunedOriginals(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	admin := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(18, "artifact-history-admin")})
	reader := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(18, "artifact-history-reader")})
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	id := artifact.ID{2}
	original, err := admin.ArtifactApply(ctx, loc, artifactInputs()[1:])
	artifactOK(t, err)
	old, err := admin.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	device := enrollArtifactActor(t, admin, reader, loc)

	list := func() []app.ArtifactHistoryVersion {
		t.Helper()
		history, err := reader.ArtifactHistory(ctx, loc, id)
		artifactOK(t, err)
		return history.Versions
	}
	expectSingle := func(commit string) {
		t.Helper()
		rows := list()
		if len(rows) != 1 || rows[0].Commit != commit || !rows[0].Current || rows[0].Export != "current" {
			t.Fatal(rows)
		}
	}
	expectSingle(original.Commit)
	edit, err := app.ObservedEdit(hex.EncodeToString(id[:]), []string{original.Commit}, false)
	artifactOK(t, err)
	edit.Source = strings.NewReader("A=two\n")
	latest, err := reader.ArtifactApply(ctx, loc, []app.ArtifactInput{edit})
	artifactOK(t, err)
	expectSingle(latest.Commit)

	var key artifact.Digest
	_, err = hex.Decode(key[:], []byte(old.Keys))
	artifactOK(t, err)
	_, err = admin.ArtifactGrantHistory(ctx, loc, device, key)
	artifactOK(t, err)
	rows := list()
	if len(rows) != 2 {
		t.Fatal(rows)
	}
	for _, row := range rows {
		if row.Commit == original.Commit && (row.Current || row.Export != "history" || row.Deleted) {
			t.Fatal(row)
		}
	}
	cut, err := admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	_, err = admin.ArtifactPrune(ctx, loc, cut)
	artifactOK(t, err)
	expectSingle(latest.Commit)
}
