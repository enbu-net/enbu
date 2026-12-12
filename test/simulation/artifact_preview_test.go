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

func TestArtifactStatusUsesImmutableMetadata(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	admin := artifactSimulationApp(t, backend)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	var reads, chunks int
	peer := artifactSimulationApp(t, storagetest.Wrap(backend, storagetest.Hooks{
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, id digest.Digest) ([]byte, error) {
			reads++
			if kind == storage.ArtifactChunk || kind == storage.ArtifactManifest {
				chunks++
			}
			return next.FetchHead(ctx, kind, scope, id)
		},
	}))
	enrollArtifactActor(t, admin, peer, loc)
	_, err = admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	_, err = admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	_, err = admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	for i := range 2 {
		reads = 0
		view, err := peer.ArtifactQuery(ctx, loc)
		artifactOK(t, err)
		if !view.MetadataOnly || len(view.Artifacts) != 2 || len(view.Artifacts[0].Candidates) != 2 || chunks != 0 || i == 1 && reads != 0 {
			t.Fatalf("query %d: %d reads, %d material reads", i, reads, chunks)
		}
	}
	_, err = peer.ArtifactQueue(ctx, loc, artifactInputs())
	artifactOK(t, err)
	if chunks == 0 {
		t.Fatal("preview advanced verified pin")
	}
}

func TestArtifactUnpublishedRecoveryAndCleanup(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	admin, peer := artifactSimulationApp(t, backend), artifactSimulationApp(t, backend)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	enrollArtifactActor(t, admin, peer, loc)
	item, err := peer.ArtifactQueue(ctx, loc, artifactInputs())
	artifactOK(t, err)
	_, err = admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	view, err := peer.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(view.Outbox) != 0 || len(view.Recovery) != 1 || view.Recovery[0] != item.Commit {
		t.Fatal("unpublished bytes not offered for recovery")
	}
	recovered, err := peer.ArtifactRecover(ctx, loc, artifactDigest(t, item.Commit))
	artifactOK(t, err)
	verified, err := peer.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	assertArtifactPair(t, verified, recovered.Commit)
	dir := filepath.Join(peer.DataDir, "artifacts", loc.Workspace, loc.Genesis, loc.Scope, "outbox")
	remaining, err := os.ReadDir(dir)
	artifactOK(t, err)
	if len(remaining) != 0 || len(verified.Recovery) != 0 {
		t.Fatal("acknowledged spool not reclaimed")
	}
}

func TestArtifactBatchInlineBudget(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	device := artifactSimulationApp(t, storagetest.NewMemory())
	loc, err := device.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	inputs := make([]app.ArtifactInput, 32)
	for i := range inputs {
		inputs[i] = app.ArtifactInput{ID: artifact.ID{byte(i + 1)}, Metadata: artifactMetadata("settings"), Source: bytes.NewReader(make([]byte, artifact.MaxInlineBytes))}
	}
	result, err := device.ArtifactApply(ctx, loc, inputs)
	artifactOK(t, err)
	view, err := device.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(view.Artifacts) != len(inputs) {
		t.Fatal("batch was split")
	}
	assertArtifactPair(t, view, result.Commit)
}

func TestArtifactLocalExportAfterRemoval(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	admin, peer := artifactSimulationApp(t, store), artifactSimulationApp(t, store)
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	device := enrollArtifactActor(t, admin, peer, loc)
	staged, err := peer.ArtifactQueue(ctx, loc, artifactInputs())
	artifactOK(t, err)
	_, err = admin.ArtifactRemoveMember(ctx, loc, device)
	artifactOK(t, err)
	if _, err := peer.ArtifactRetry(ctx, loc, staged.Outbox); err == nil {
		t.Fatal("removed device uploaded")
	}
	peer.Storage = storagetest.NewMemory()
	for i, want := range [][]byte{bytes.Repeat([]byte{0, 255}, 20000), []byte("A=one\n")} {
		var b bytes.Buffer
		artifactOK(t, peer.ArtifactExportLocal(ctx, loc, staged.Outbox, artifact.ID{byte(i + 1)}, &b))
		if !bytes.Equal(b.Bytes(), want) {
			t.Fatal("lost local edit")
		}
	}
}

func TestArtifactReplicaSkipsAcceptedChanges(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	var reads int
	peer := artifactSimulationApp(t, storagetest.Wrap(store, storagetest.Hooks{FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, id digest.Digest) ([]byte, error) {
		if kind == storage.ArtifactCommit || kind == storage.ArtifactChanges {
			reads++
		}
		return next.FetchHead(ctx, kind, scope, id)
	}}))
	loc, err := peer.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	sent, err := peer.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	reads = 0
	view, err := peer.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	assertArtifactPair(t, view, sent.Commit)
	if reads != 0 {
		t.Fatalf("read %d already accepted records", reads)
	}
	var out bytes.Buffer
	artifactOK(t, peer.ArtifactExportView(ctx, loc, artifact.ID{1}, &out))
	if reads != 0 || out.Len() != 40000 {
		t.Fatalf("incremental export: %d metadata reads, %d bytes", reads, out.Len())
	}
}

func artifactPullFixture(t *testing.T) (*app.App, app.ArtifactLocation, app.ArtifactApplyResult) {
	t.Helper()
	device := artifactSimulationApp(t, storagetest.NewMemory())
	device.RepositoryDir = t.TempDir()
	loc, err := device.ArtifactInit(t.Context(), artifactFixtureURL)
	artifactOK(t, err)
	sent, err := device.ArtifactApply(t.Context(), loc, artifactInputs())
	artifactOK(t, err)
	return device, loc, sent
}

func TestArtifactPullRechecksLocalBytesBeforeAnyWrite(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, before, after string }{
		{"appeared matching target", "", "A=one\n"},
		{"disappeared", "A=one\n", ""},
		{"edited to target", "other", "A=one\n"},
		{"edited locally", "A=one\n", "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a, loc, _ := artifactPullFixture(t)
			if tc.before != "" {
				artifactWrite(t, a, "settings", []byte(tc.before))
			}
			plan, err := a.PreviewArtifactPull(t.Context(), loc)
			artifactOK(t, err)
			path := filepath.Join(a.RepositoryDir, "settings")
			if tc.after == "" {
				artifactOK(t, os.Remove(path))
			} else {
				artifactWrite(t, a, "settings", []byte(tc.after))
			}
			written, err := a.ApplyArtifactPull(t.Context(), loc, plan, true)
			if !errors.Is(err, artifact.ErrConflict) || len(written) != 0 {
				t.Fatalf("accepted stale local snapshot: %v %v", written, err)
			}
			if _, err := os.Stat(filepath.Join(a.RepositoryDir, "file.bin")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("wrote the earlier output")
			}
			got, err := os.ReadFile(path)
			if tc.after == "" && !errors.Is(err, os.ErrNotExist) || string(got) != tc.after {
				t.Fatal("changed local file", err)
			}
		})
	}
}

func TestArtifactPullRechecksBaseEvenWhenBytesMatch(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a, loc, first := artifactPullFixture(t)
	_, err := a.ArtifactPull(ctx, loc, []string{"settings"})
	artifactOK(t, err)
	in := artifactInputs()[1:]
	in[0].Observed = []artifact.Version{{Artifact: in[0].ID, Commit: artifactDigest(t, first.Commit)}}
	in[0].Metadata.Tags = []string{"updated"}
	_, err = a.ArtifactApply(ctx, loc, in)
	artifactOK(t, err)
	plan, err := a.PreviewArtifactPull(ctx, loc)
	artifactOK(t, err)
	// A second command accepts the same bytes from a different revision.
	_, err = a.ArtifactPull(ctx, loc, []string{"settings"})
	artifactOK(t, err)
	if written, err := a.ApplyArtifactPull(ctx, loc, plan, false); !errors.Is(err, artifact.ErrConflict) || len(written) != 0 {
		t.Fatalf("accepted changed working base: %v %v", written, err)
	}
}

func TestArtifactPullOnlyRechecksApprovedPaths(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	a, loc, _ := artifactPullFixture(t)
	_, err := a.ArtifactPull(ctx, loc, []string{"settings"})
	artifactOK(t, err)
	// A directory blocks the new output. The tracked file is still eligible.
	artifactOK(t, os.Mkdir(filepath.Join(a.RepositoryDir, "file.bin"), 0700))
	plan, err := a.PreviewArtifactPull(ctx, loc)
	artifactOK(t, err)
	if len(plan.Pending) != 1 || plan.Pending[0] != "file.bin" {
		t.Fatal(plan.Pending)
	}
	artifactWrite(t, a, "other.txt", []byte("unrelated edit"))
	_, err = a.ArtifactTrack(ctx, loc, "other.txt", artifact.Metadata{})
	artifactOK(t, err)
	written, err := a.ApplyArtifactPull(ctx, loc, plan, false)
	if err != nil || len(written) != 1 || written[0] != "settings" {
		t.Fatal(written, err)
	}
}
