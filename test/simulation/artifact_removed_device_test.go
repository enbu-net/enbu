package simulation

import (
	"bytes"
	"crypto/sha512"
	"encoding/hex"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

// A writer's push races its own removal. spec/artifact.md: the removed
// device's Commits left outside the cut are never accepted, so none of them
// may be offered to an administrator for recovery.
func TestArtifactRemovedWritersCommitIsNotRecoverable(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	adminStore := &beforeCut{Store: &Store{Store: backend, Tape: NewTape(12, "removed-admin")}}
	admin := artifactSimulationApp(t, adminStore)
	writer := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(12, "removed-writer")})
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	device := enrollArtifactActor(t, admin, writer, loc)
	initial, err := admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	var late app.ArtifactApplyResult
	adminStore.action = func() error {
		writes := artifactInputs()[1:]
		version := artifact.Version{Artifact: writes[0].ID}
		if _, err := hex.Decode(version.Commit[:], []byte(initial.Commit)); err != nil {
			return err
		}
		writes[0].Observed = []artifact.Version{version}
		writes[0].Source = bytes.NewBufferString("A=from-removed-device\n")
		late, err = writer.ArtifactApply(ctx, loc, writes)
		return err
	}
	_, err = admin.ArtifactRemoveMember(ctx, loc, device)
	artifactOK(t, err)
	if late.Commit == "" {
		t.Fatal("the writer's push did not race the removal")
	}
	view, err := admin.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if slices.Contains(view.Recovery, late.Commit) {
		t.Fatalf("the removed device's Commit is offered for recovery: %v", view.Recovery)
	}
}

// Anyone holding an earlier epoch key can publish a Commit naming that epoch
// whose changes cannot be read. It is left out of recovery and must not stop
// other devices from loading the workspace.
func TestArtifactUnreadableEarlierCommitDoesNotStopLoading(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	admin := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(12, "unreadable-admin")})
	writer := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(12, "unreadable-writer")})
	other := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(12, "unreadable-other")})
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	_, err = admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	enrollArtifactActor(t, admin, writer, loc)
	removed := enrollArtifactActor(t, admin, other, loc)
	before, err := writer.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	_, err = admin.ArtifactRemoveMember(ctx, loc, removed)
	artifactOK(t, err)
	_, err = admin.ArtifactQuery(ctx, loc)
	artifactOK(t, err)

	// The writer is still a member and names the epoch before the removal.
	dev, err := writer.Identities.Load(ctx, loc.Workspace)
	artifactOK(t, err)
	var c repository.Commit
	decodeHex(t, c.Workspace[:], loc.Workspace)
	decodeHex(t, c.Scope[:], loc.Scope)
	decodeHex(t, c.Control[:], before.Control)
	decodeHex(t, c.Keys[:], before.Keys)
	garbage := []byte("not an age file")
	c.Payload = sha512.Sum384(garbage)
	wire, _, err := c.Sign(dev.Signer)
	artifactOK(t, err)
	artifactOK(t, backend.Publish(ctx, storage.Object{Kind: storage.ArtifactChanges, Rev: storage.Sum(garbage), Head: garbage}))
	artifactOK(t, backend.Publish(ctx, storage.Object{Kind: storage.ArtifactCommit, Rev: storage.Sum(wire), Head: wire}))

	view, err := admin.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(view.Recovery) != 0 {
		t.Fatalf("an unreadable Commit is offered for recovery: %v", view.Recovery)
	}
	_, err = admin.ArtifactApply(ctx, loc, artifactInputs()[1:])
	artifactOK(t, err)
}

// A teammate pulls the removed device's edit before the removal reaches it.
// It must still load the workspace afterwards, and keeps that edit in its
// own recovery, as for any Commit it accepted that the cut leaves out.
func TestArtifactAcceptedEditOfARemovedDeviceKeepsLoading(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	adminStore := &beforeCut{Store: &Store{Store: backend, Tape: NewTape(12, "accepted-admin")}}
	admin := artifactSimulationApp(t, adminStore)
	writer := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(12, "accepted-writer")})
	teammate := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(12, "accepted-teammate")})
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	device := enrollArtifactActor(t, admin, writer, loc)
	enrollArtifactActor(t, admin, teammate, loc)
	initial, err := admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	var late app.ArtifactApplyResult
	adminStore.action = func() error {
		writes := artifactInputs()[1:]
		version := artifact.Version{Artifact: writes[0].ID}
		if _, err := hex.Decode(version.Commit[:], []byte(initial.Commit)); err != nil {
			return err
		}
		writes[0].Observed = []artifact.Version{version}
		writes[0].Source = bytes.NewBufferString("A=from-removed-device\n")
		if late, err = writer.ArtifactApply(ctx, loc, writes); err != nil {
			return err
		}
		read := artifact.Version{Artifact: writes[0].ID}
		if _, err := hex.Decode(read.Commit[:], []byte(late.Commit)); err != nil {
			return err
		}
		var out bytes.Buffer
		return teammate.ArtifactExport(ctx, loc, read, &out)
	}
	_, err = admin.ArtifactRemoveMember(ctx, loc, device)
	artifactOK(t, err)
	view, err := teammate.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if !slices.Contains(view.Recovery, late.Commit) {
		t.Fatalf("the accepted edit is not in the teammate's recovery: %v", view.Recovery)
	}
	adminView, err := admin.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if slices.Contains(adminView.Recovery, late.Commit) {
		t.Fatalf("the removed device's Commit is offered to the administrator: %v", adminView.Recovery)
	}
}

func decodeHex(t *testing.T, dst []byte, s string) {
	t.Helper()
	if _, err := hex.Decode(dst, []byte(s)); err != nil {
		t.Fatal(err)
	}
}
