package simulation

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactRetryRecoveryAcrossSecondCut(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	remote := &Store{Store: backend, Tape: NewTape(42, "retry-another-cut")}
	admin, editor := artifactSimulationApp(t, backend), artifactSimulationApp(t, remote)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	enrollArtifactActor(t, admin, editor, loc)
	edit, err := editor.ArtifactQueue(ctx, loc, artifactInputs())
	artifactOK(t, err)
	original := artifactDigest(t, edit.Commit)
	enrollArtifactActor(t, admin, artifactSimulationApp(t, backend), loc)
	remote.Arm(Fault{Method: "publish", At: 1, Mode: "before"})
	stale, err := editor.ArtifactRecover(ctx, loc, original)
	if !errors.Is(err, ErrOffline) || stale.Commit == "" {
		t.Fatal(stale, err)
	}
	remote.Arm(Fault{})
	enrollArtifactActor(t, admin, artifactSimulationApp(t, backend), loc)
	sent, err := editor.ArtifactRecover(ctx, loc, original)
	artifactOK(t, err)
	if sent.Commit == stale.Commit || sent.Outbox == stale.Outbox {
		t.Fatal("replaced old attempt in place")
	}
	enrollArtifactActor(t, admin, artifactSimulationApp(t, backend), loc)
	view, err := editor.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(view.Artifacts) != 2 || len(view.Recovery) != 0 || len(view.Outbox) != 0 {
		t.Fatal(view.Recovery, view.Outbox)
	}
	assertArtifactPair(t, view, sent.Commit)
	for _, id := range []artifact.Digest{original, artifactDigest(t, stale.Commit)} {
		if _, err := editor.ArtifactRecover(ctx, loc, id); !errors.Is(err, artifact.ErrDependency) {
			t.Fatal(err)
		}
	}
}

func TestArtifactDeletionAckAfterReplicaReload(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	remote := &Store{Store: storagetest.NewMemory(), Tape: NewTape(24, "replica-remove")}
	a := artifactSimulationApp(t, remote)
	a.RepositoryDir = t.TempDir()
	loc, err := a.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	artifactWrite(t, a, "tracked", []byte("first"))
	_, err = a.ArtifactTrack(ctx, loc, "tracked", artifact.Metadata{})
	artifactOK(t, err)
	_, err = a.ArtifactPush(ctx, loc)
	artifactOK(t, err)
	another := artifactInputs()
	_, err = a.ArtifactApply(ctx, loc, another)
	artifactOK(t, err)
	remote.Arm(Fault{Method: "publish", At: 2, Mode: "after"})
	sent, err := a.ArtifactRemove(ctx, loc, "tracked")
	if !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
	remote.Arm(Fault{})
	// Another operation sees and snapshots the tombstone before retry.
	_, err = a.ArtifactPull(ctx, loc, []string{another[0].Metadata.Name})
	artifactOK(t, err)
	_, err = a.ArtifactRetry(ctx, loc, sent.Outbox)
	artifactOK(t, err)
	view, err := a.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(view.Files) != 1 || view.Files[0].Path != another[0].Metadata.Name {
		t.Fatal("retained deleted mapping")
	}
}
