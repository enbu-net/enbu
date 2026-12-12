package simulation

import (
	"bytes"
	"encoding/hex"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func artifactDigest(t *testing.T, s string) artifact.Digest {
	t.Helper()
	var d artifact.Digest
	_, err := hex.Decode(d[:], []byte(s))
	artifactOK(t, err)
	return d
}

func TestArtifactRetryAcrossHistoryGrant(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	admin, editor := artifactSimulationApp(t, backend), artifactSimulationApp(t, backend)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	old, err := admin.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	id := enrollArtifactActor(t, admin, editor, loc)
	queued, err := editor.ArtifactQueue(ctx, loc, artifactInputs())
	artifactOK(t, err)
	_, err = admin.ArtifactGrantHistory(ctx, loc, id, artifactDigest(t, old.Keys))
	artifactOK(t, err)
	published, err := editor.ArtifactRetry(ctx, loc, queued.Outbox)
	artifactOK(t, err)
	if queued.Commit != published.Commit {
		t.Fatal("retry changed signed bytes")
	}
}

func TestArtifactRecoverCausalBranchOnAnotherDevice(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	remote := &beforeCut{Store: backend}
	admin := artifactSimulationApp(t, remote)
	editor, peer := artifactSimulationApp(t, backend), artifactSimulationApp(t, backend)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	enrollArtifactActor(t, admin, editor, loc)
	enrollArtifactActor(t, admin, peer, loc)
	var parent, child artifact.Digest
	remote.action = func() error {
		first, err := editor.ArtifactApply(ctx, loc, artifactInputs())
		if err != nil {
			return err
		}
		parent = artifactDigest(t, first.Commit)
		inputs := artifactInputs()
		for i := range inputs {
			inputs[i].Observed = []artifact.Version{{Commit: parent, Artifact: inputs[i].ID}}
		}
		inputs[1].Source = bytes.NewBufferString("A=second\n")
		second, err := editor.ArtifactApply(ctx, loc, inputs)
		if err != nil {
			return err
		}
		child = artifactDigest(t, second.Commit)
		return nil
	}
	_, err = admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	for _, device := range []*app.App{admin, editor, peer} {
		view, err := device.ArtifactQuery(ctx, loc)
		artifactOK(t, err)
		if len(view.Recovery) != 2 {
			t.Fatalf("found %d of two late commits", len(view.Recovery))
		}
	}
	_, err = peer.ArtifactRecover(ctx, loc, parent)
	artifactOK(t, err)
	_, err = admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	imported, err := editor.ArtifactRecover(ctx, loc, child)
	artifactOK(t, err)
	verified, err := peer.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(verified.Recovery) != 0 || len(verified.Artifacts) != 2 {
		t.Fatal("incomplete import")
	}
	assertArtifactPair(t, verified, imported.Commit)
}

func TestArtifactRecoveryLostReplyUsesNormalRetry(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	remote := &beforeCut{Store: backend}
	admin := artifactSimulationApp(t, remote)
	transport := &Store{Store: backend, Tape: NewTape(45, "recover-retry")}
	editor := artifactSimulationApp(t, transport)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	enrollArtifactActor(t, admin, editor, loc)
	var source app.ArtifactApplyResult
	remote.action = func() error {
		transport.Arm(Fault{Method: "publish", At: 4, Mode: "after"})
		source, err = editor.ArtifactApply(ctx, loc, artifactInputs())
		if !errors.Is(err, ErrOffline) {
			t.Fatalf("expected lost reply: %v", err)
		}
		transport.Arm(Fault{})
		return nil
	}
	_, err = admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	view, err := editor.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if !slices.Equal(view.Recovery, []string{source.Commit}) {
		t.Fatal("unknown result missing from recovery")
	}
	transport.Arm(Fault{Method: "publish", At: 4, Mode: "after"})
	imported, err := editor.ArtifactRecover(ctx, loc, artifactDigest(t, source.Commit))
	if !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
	transport.Arm(Fault{})
	_, err = editor.ArtifactRetry(ctx, loc, imported.Outbox)
	artifactOK(t, err)
	verified, err := editor.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(verified.Recovery) != 0 {
		t.Fatal("retry left the original recoverable")
	}
	assertArtifactPair(t, verified, imported.Commit)
}

func TestArtifactResumePruneAfterMembershipCut(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	remote := &Store{Store: backend, Tape: NewTape(71, "prune-resume")}
	admin := artifactSimulationApp(t, remote)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	original, err := admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	peer := artifactSimulationApp(t, backend)
	enrollArtifactActor(t, admin, peer, loc)
	plan, err := admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	remote.Arm(Fault{Method: "delete", At: 2, Mode: "after"})
	if _, err := admin.ArtifactPrune(ctx, loc, plan); !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
	remote.Arm(Fault{})
	enrollArtifactActor(t, admin, artifactSimulationApp(t, backend), loc)
	_, err = admin.ArtifactPrune(ctx, loc, plan)
	artifactOK(t, err)
	view, err := peer.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	assertArtifactPair(t, view, original.Commit)
	if len(view.Artifacts) != 2 {
		t.Fatal("missing baseline")
	}
}

func TestArtifactLateWorkWaitsForHistoryGrant(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	remote := &beforeCut{Store: backend}
	admin := artifactSimulationApp(t, remote)
	writer, reader := artifactSimulationApp(t, backend), artifactSimulationApp(t, backend)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	enrollArtifactActor(t, admin, writer, loc)
	prior, err := admin.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	var late app.ArtifactApplyResult
	remote.action = func() error {
		late, err = writer.ArtifactApply(ctx, loc, artifactInputs())
		return err
	}
	device := enrollArtifactActor(t, admin, reader, loc)
	preview, err := reader.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(preview.Recovery) != 0 || !slices.Contains(preview.Pending, artifactDigest(t, late.Commit)) {
		t.Fatal("promised unreadable recovery")
	}
	_, err = admin.ArtifactGrantHistory(ctx, loc, device, artifactDigest(t, prior.Keys))
	artifactOK(t, err)
	preview, err = reader.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(preview.Pending) != 0 || !slices.Equal(preview.Recovery, []string{late.Commit}) {
		t.Fatal("grant did not enable recovery")
	}
}
