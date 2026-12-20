package simulation

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

const artifactFixtureURL = "s3://artifact-simulation"

func TestArtifactOutboxBoundaries(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"before", "after", "crash-before", "crash-after"} {
		for n := 1; n <= 4; n++ {
			t.Run(fmt.Sprintf("%s/%d", mode, n), func(t *testing.T) {
				t.Parallel()
				simulateArtifactOutbox(t, mode, n)
			})
		}
	}
}

func simulateArtifactOutbox(t *testing.T, mode string, n int) {
	t.Helper()
	ctx := t.Context()
	remote := &Store{Store: storagetest.NewMemory(), Tape: NewTape(11, "artifact-outbox")}
	device := artifactSimulationApp(t, remote)
	loc, err := device.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	remote.Arm(Fault{Method: "publish", At: n, Mode: mode})
	err = catchCrash(func() error {
		_, err := device.ArtifactApply(ctx, loc, artifactInputs())
		return err
	})
	if !errors.Is(err, ErrOffline) && !errors.Is(err, ErrCrash) {
		t.Fatal(err)
	}
	if remote.faultHits != 1 {
		t.Fatal("write boundary fault was not taken")
	}
	remote.Arm(Fault{})
	restarted := &app.App{DataDir: device.DataDir, Identities: device.Identities, Storage: remote}
	view, err := restarted.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	want := 0
	if n == 4 && (mode == "after" || mode == "crash-after") {
		want = 2
	}
	if len(view.Artifacts) != want || len(view.Outbox) != 1 {
		t.Fatalf("interrupted state has %d artifacts and %d queued commits", len(view.Artifacts), len(view.Outbox))
	}
	result, err := restarted.ArtifactRetry(ctx, loc, view.Outbox[0])
	artifactOK(t, err)
	verified, err := restarted.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(verified.Outbox) != 0 || len(verified.Artifacts) != 2 {
		t.Fatal("retry did not acknowledge a complete Commit")
	}
	assertArtifactPair(t, verified, result.Commit)
}

func assertArtifactPair(t *testing.T, view app.ArtifactQuery, commit string) {
	t.Helper()
	for _, row := range view.Artifacts {
		if len(row.Candidates) != 1 || row.Candidates[0].Commit != commit {
			t.Fatal("retry created another candidate")
		}
	}
}

func artifactInputs() []app.ArtifactInput {
	return []app.ArtifactInput{
		{ID: artifact.ID{1}, Metadata: artifactMetadata("file.bin"), Source: bytes.NewReader(bytes.Repeat([]byte{0, 255}, 20000))},
		{ID: artifact.ID{2}, Metadata: artifactMetadata("settings"), Source: bytes.NewReader([]byte("A=one\n"))},
	}
}

func artifactMetadata(name string) artifact.Metadata {
	return artifact.Metadata{Name: name, Mode: artifact.Opaque, MediaType: "application/octet-stream", Tags: []string{}, Annotations: map[string]string{}}
}

func artifactSimulationApp(t *testing.T, s storage.Store) *app.App {
	t.Helper()
	return &app.App{DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: s}
}

func artifactOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// beforeCut interleaves the other device's commit immediately before the
// administrator publishes the new Control, after the baseline was frozen.
type beforeCut struct {
	storage.Store
	action func() error
}

func (s *beforeCut) Publish(ctx context.Context, o storage.Object) error {
	if s.action != nil && o.Kind == storage.ArtifactControl {
		action := s.action
		s.action = nil
		if err := action(); err != nil {
			return err
		}
	}
	return s.Store.Publish(ctx, o)
}

func TestArtifactEpochRaceAndRecovery(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	adminStore := &beforeCut{Store: &Store{Store: backend, Tape: NewTape(12, "artifact-cut")}}
	admin := artifactSimulationApp(t, adminStore)
	writer := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(12, "artifact-writer")})
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	enrollArtifactActor(t, admin, writer, loc)
	initial, err := admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	var late app.ArtifactApplyResult
	adminStore.action = func() error {
		writes := artifactInputs()
		for i := range writes {
			version := artifact.Version{Artifact: writes[i].ID}
			if _, err := hex.Decode(version.Commit[:], []byte(initial.Commit)); err != nil {
				return err
			}
			writes[i].Observed = []artifact.Version{version}
		}
		writes[1].Source = bytes.NewBufferString("A=offline\n")
		late, err = writer.ArtifactApply(ctx, loc, writes)
		return err
	}
	next, err := admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	_, err = admin.ArtifactPrune(ctx, loc, next)
	artifactOK(t, err)
	resumeArtifactRace(t, writer, loc, late.Commit)
}

func enrollArtifactActor(t *testing.T, admin, writer *app.App, loc app.ArtifactLocation) artifact.Digest {
	t.Helper()
	e, err := writer.ArtifactEnroll(t.Context(), loc)
	artifactOK(t, err)
	var id artifact.Digest
	_, err = hex.Decode(id[:], []byte(e.Device))
	artifactOK(t, err)
	_, err = admin.ArtifactAdmit(t.Context(), loc, e.Request, id)
	artifactOK(t, err)
	return id
}

func resumeArtifactRace(t *testing.T, writer *app.App, loc app.ArtifactLocation, late string) {
	t.Helper()
	view, err := writer.ArtifactQuery(t.Context(), loc)
	artifactOK(t, err)
	if len(view.Recovery) != 1 || view.Recovery[0] != late {
		t.Fatal("late Commit was lost across the cut")
	}
	var id artifact.Digest
	_, err = hex.Decode(id[:], []byte(late))
	artifactOK(t, err)
	result, err := writer.ArtifactRecover(t.Context(), loc, id)
	artifactOK(t, err)
	fresh, err := writer.ArtifactQuery(t.Context(), loc)
	artifactOK(t, err)
	if len(fresh.Recovery) != 0 || len(fresh.Artifacts) != 2 {
		t.Fatal("recovery did not preserve the atomic edit")
	}
	assertArtifactPair(t, fresh, result.Commit)
	var v artifact.Version
	v.Artifact = artifact.ID{2}
	_, err = hex.Decode(v.Commit[:], []byte(result.Commit))
	artifactOK(t, err)
	var out bytes.Buffer
	artifactOK(t, writer.ArtifactExport(t.Context(), loc, v, &out))
	if out.String() != "A=offline\n" {
		t.Fatal("recovery changed content")
	}
}

func TestArtifactPruneResumesAfterLostDeleteReply(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	remote := &Store{Store: storagetest.NewMemory(), Tape: NewTape(13, "artifact-delete")}
	admin := artifactSimulationApp(t, remote)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	edit, err := admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	cut, err := admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	remote.Arm(Fault{Method: "delete", At: 2, Mode: "after"})
	if _, err := admin.ArtifactPrune(ctx, loc, cut); !errors.Is(err, ErrOffline) {
		t.Fatal(err)
	}
	remote.Arm(Fault{})
	_, err = admin.ArtifactPrune(ctx, loc, cut)
	artifactOK(t, err)
	var version artifact.Version
	version.Artifact = artifact.ID{1}
	_, err = hex.Decode(version.Commit[:], []byte(edit.Commit))
	artifactOK(t, err)
	artifactOK(t, admin.ArtifactExport(ctx, loc, version, io.Discard))
	ids, err := remote.Discover(ctx, storage.ArtifactCommit)
	if err != nil || len(ids) != 0 {
		t.Fatal(ids, err)
	}
}

// Keys, chunk, manifest, retirement plan, baseline, inventory, Checkpoint, Control.
const cutPublications = 8

func TestArtifactCutPublicationBoundaries(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"before", "after", "crash-before", "crash-after"} {
		for n := 1; n <= cutPublications; n++ {
			t.Run(fmt.Sprintf("%s/%d", mode, n), func(t *testing.T) {
				t.Parallel()
				simulateArtifactCut(t, mode, n)
			})
		}
	}
}

func simulateArtifactCut(t *testing.T, mode string, n int) {
	t.Helper()
	ctx := t.Context()
	remote := &Store{Store: storagetest.NewMemory(), Tape: NewTape(14, "artifact-cut-boundaries")}
	device := artifactSimulationApp(t, remote)
	loc, err := device.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	initial, err := device.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	prior, err := device.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	remote.Arm(Fault{Method: "publish", At: n, Mode: mode})
	err = catchCrash(func() error {
		_, err := device.ArtifactPreparePrune(ctx, loc)
		return err
	})
	if remote.faultHits != 1 || !errors.Is(err, ErrOffline) && !errors.Is(err, ErrCrash) {
		t.Fatal("wrong cut fault", err)
	}
	remote.Arm(Fault{})
	restarted := &app.App{DataDir: device.DataDir, Identities: device.Identities, Storage: remote}
	fresh, err := restarted.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(fresh.Artifacts) != 2 {
		t.Fatal("incomplete baseline became visible")
	}
	assertArtifactPair(t, fresh, initial.Commit)
	activated := n == cutPublications && (mode == "after" || mode == "crash-after")
	if (fresh.Control != prior.Control) != activated {
		t.Fatal("wrong cut activation")
	}
	if fresh.Management == "" || len(fresh.Outbox) != 0 {
		t.Fatal("lost the management attempt or queued it as a data edit")
	}
	resumed, err := restarted.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	if resumed != artifactDigest(t, fresh.Management) {
		t.Fatal("resuming created a different signed Control")
	}
	done, err := restarted.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if done.Control != fresh.Management || done.Management != "" {
		t.Fatal("published Control not acknowledged")
	}
}

func TestArtifactHistoryAndRevocation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	admin := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(15, "artifact-admin")})
	reader := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(15, "artifact-reader")})
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	first, err := admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	old, err := admin.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	device := enrollArtifactActor(t, admin, reader, loc)
	var version artifact.Version
	version.Artifact = artifact.ID{2}
	_, err = hex.Decode(version.Commit[:], []byte(first.Commit))
	artifactOK(t, err)
	artifactOK(t, reader.ArtifactExport(ctx, loc, version, io.Discard))
	if err := reader.ArtifactExportHistory(ctx, loc, version, io.Discard); err == nil {
		t.Fatal("admission exposed historical epoch")
	}
	var key artifact.Digest
	_, err = hex.Decode(key[:], []byte(old.Keys))
	artifactOK(t, err)
	_, err = admin.ArtifactGrantHistory(ctx, loc, device, key)
	artifactOK(t, err)
	artifactOK(t, reader.ArtifactExportHistory(ctx, loc, version, io.Discard))
	_, err = admin.ArtifactRemoveMember(ctx, loc, device)
	artifactOK(t, err)
	if _, err := reader.ArtifactApply(ctx, loc, artifactInputs()); err == nil {
		t.Fatal("removed writer still published")
	}
}

func TestArtifactQueueIsLocalUntilPublish(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	device := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(16, "artifact-stage")})
	loc, err := device.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	edit, err := device.ArtifactQueue(ctx, loc, artifactInputs())
	artifactOK(t, err)
	ids, err := backend.Discover(ctx, storage.ArtifactCommit)
	if err != nil || len(ids) != 0 {
		t.Fatal(ids, err)
	}
	result, err := device.ArtifactRetry(ctx, loc, edit.Outbox)
	artifactOK(t, err)
	if edit.Commit != result.Commit {
		t.Fatal("publish did not use the queued bytes")
	}
}

// A writer's Commit whose changes never arrive stays pending for good. The
// administrator can still remove that writer's device: the cut leaves the
// Commit out, and the app accepts its own new Control although the Commit
// cannot be kept for recovery.
func TestArtifactRemovalPastUnresolvableCommit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	admin := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(16, "artifact-admin")})
	writer := artifactSimulationApp(t, &Store{Store: backend, Tape: NewTape(16, "artifact-writer")})
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	_, err = admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	device := enrollArtifactActor(t, admin, writer, loc)
	before, err := backend.Discover(ctx, storage.ArtifactChanges)
	artifactOK(t, err)
	seen := map[string]bool{}
	for _, id := range before {
		seen[id.String()] = true
	}
	_, err = writer.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	after, err := backend.Discover(ctx, storage.ArtifactChanges)
	artifactOK(t, err)
	for _, id := range after {
		if !seen[id.String()] {
			artifactOK(t, backend.Delete(ctx, storage.ArtifactChanges, id))
		}
	}
	if _, err := admin.ArtifactRemoveMember(ctx, loc, device); err != nil {
		t.Fatalf("removal past a commit whose changes are absent: %v", err)
	}
	if _, err := writer.ArtifactApply(ctx, loc, artifactInputs()); err == nil {
		t.Fatal("removed writer still published")
	}
}
