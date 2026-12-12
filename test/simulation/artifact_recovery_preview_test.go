package simulation

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

func TestArtifactRecoveryPreviewLocalEditAndDeletion(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	admin, peer := artifactSimulationApp(t, store), artifactSimulationApp(t, store)
	peer.RepositoryDir = t.TempDir()
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	enrollArtifactActor(t, admin, peer, loc)
	first, err := admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	inputs := artifactInputs()
	paths := []string{inputs[0].Metadata.Name, inputs[1].Metadata.Name}
	_, err = peer.ArtifactPull(ctx, loc, paths)
	artifactOK(t, err)
	parent := artifactDigest(t, first.Commit)
	for i := range inputs {
		inputs[i].Observed = []artifact.Version{{Artifact: inputs[i].ID, Commit: parent}}
	}
	inputs[1].Source = nil
	edit, err := peer.ArtifactQueue(ctx, loc, inputs)
	artifactOK(t, err)
	_, err = admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	inputs[0].Source = bytes.NewBufferString("concurrent")
	_, err = admin.ArtifactApply(ctx, loc, inputs[:1])
	artifactOK(t, err)
	pin := filepath.Join(peer.DataDir, "artifacts", loc.Workspace, loc.Genesis, loc.Scope, "pin.cbor")
	before, err := os.ReadFile(pin)
	artifactOK(t, err)
	plan, err := peer.PreviewArtifactRecovery(ctx, loc, artifactDigest(t, edit.Commit))
	artifactOK(t, err)
	if plan.Commit != edit.Commit || len(plan.Changes) != 2 {
		t.Fatal(plan)
	}
	a, b := plan.Changes[0], plan.Changes[1]
	if a.Path != paths[0] || a.Name != paths[0] || a.Deleted || a.Size != 40000 || !a.Conflict || a.MissingBase {
		t.Fatal(a)
	}
	if b.Path != paths[1] || b.Name != paths[1] || !b.Deleted || b.Size != 0 || b.Conflict || b.MissingBase {
		t.Fatal(b)
	}
	after, err := os.ReadFile(pin)
	artifactOK(t, err)
	if !bytes.Equal(before, after) {
		t.Fatal("preview advanced the pin")
	}
	if data, err := os.ReadFile(filepath.Join(peer.RepositoryDir, paths[1])); err != nil || string(data) != "A=one\n" {
		t.Fatal("preview changed working copy", err)
	}
	if ids, err := store.Discover(ctx, storage.ArtifactCommit, ""); err != nil || len(ids) != 2 {
		t.Fatal("preview published", ids, err)
	}
	_, err = peer.ArtifactRecover(ctx, loc, artifactDigest(t, edit.Commit))
	artifactOK(t, err)
}

func TestArtifactRecoveryPreviewVerifiesOnlySelectedLateWork(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	remote := &beforeCut{Store: backend}
	admin, editor := artifactSimulationApp(t, remote), artifactSimulationApp(t, backend)
	var chunks int
	var unavailable bool
	viewer := artifactSimulationApp(t, storagetest.Wrap(backend, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
			if kind == storage.ArtifactChunk {
				chunks++
				if unavailable {
					return nil, storage.ErrNotFound
				}
			}
			return next.FetchHead(ctx, kind, scope, rev)
		},
	}))
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	enrollArtifactActor(t, admin, editor, loc)
	enrollArtifactActor(t, admin, viewer, loc)
	var child app.ArtifactApplyResult
	remote.action = func() error {
		first, err := editor.ArtifactApply(ctx, loc, artifactInputs())
		if err != nil {
			return err
		}
		parent := artifactDigest(t, first.Commit)
		inputs := artifactInputs()
		for i := range inputs {
			inputs[i].Observed = []artifact.Version{{Artifact: inputs[i].ID, Commit: parent}}
		}
		child, err = editor.ArtifactApply(ctx, loc, inputs)
		return err
	}
	_, err = admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	chunks = 0
	status, err := viewer.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(status.Recovery) != 2 || chunks != 0 {
		t.Fatal("listing fetched material", chunks)
	}
	plan, err := viewer.PreviewArtifactRecoveryCommit(ctx, loc, child.Commit)
	artifactOK(t, err)
	if chunks != 1 || len(plan.Changes) != 2 || !plan.Changes[0].MissingBase || !plan.Changes[1].MissingBase {
		t.Fatal(chunks, plan)
	}
	unavailable = true
	plan, err = viewer.PreviewArtifactRecoveryCommit(ctx, loc, child.Commit)
	if !errors.Is(err, storage.ErrNotFound) || len(plan.Changes) != 0 {
		t.Fatal("partial preview", plan, err)
	}
}
