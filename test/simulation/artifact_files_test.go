package simulation

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func artifactWrite(t *testing.T, a *app.App, path string, data []byte) {
	t.Helper()
	artifactOK(t, os.WriteFile(filepath.Join(a.RepositoryDir, path), data, 0o600))
}

func TestArtifactWorkingCopy(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	admin, peer := artifactSimulationApp(t, backend), artifactSimulationApp(t, backend)
	admin.RepositoryDir, peer.RepositoryDir = t.TempDir(), t.TempDir()
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	enrollArtifactActor(t, admin, peer, loc)
	names := []string{"settings", "large.bin"}
	for _, name := range names {
		artifactWrite(t, admin, name, []byte("before"))
		_, err := admin.ArtifactTrack(ctx, loc, name, artifact.Metadata{})
		artifactOK(t, err)
	}
	payload := bytes.Repeat([]byte{0, 255}, 40000)
	artifactWrite(t, admin, names[1], payload)
	first, err := admin.ArtifactPush(ctx, loc)
	artifactOK(t, err)
	view, err := peer.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(view.Artifacts) != 2 {
		t.Fatal("incomplete batch")
	}
	assertArtifactPair(t, view, first.Commit)
	_, err = peer.ArtifactPull(ctx, loc, names)
	artifactOK(t, err)
	data, err := os.ReadFile(filepath.Join(peer.RepositoryDir, names[1]))
	artifactOK(t, err)
	if !bytes.Equal(data, payload) {
		t.Fatal("push used stale add bytes")
	}
	_, err = peer.ArtifactPush(ctx, loc)
	artifactOK(t, err)
	ids, err := backend.Discover(ctx, storage.ArtifactCommit, "")
	if err != nil || len(ids) != 1 {
		t.Fatal("unchanged push published", err)
	}
	artifactWrite(t, peer, names[0], []byte("local"))
	artifactWrite(t, admin, names[0], []byte("remote"))
	_, err = admin.ArtifactPush(ctx, loc)
	artifactOK(t, err)
	if _, err := peer.ArtifactPull(ctx, loc, names[:1]); err == nil {
		t.Fatal("replaced dirty file")
	}
	data, err = os.ReadFile(filepath.Join(peer.RepositoryDir, names[0]))
	if err != nil || string(data) != "local" {
		t.Fatal("lost dirty bytes", err)
	}
}

func TestArtifactDuplicateNameCannotOverwrite(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	device := artifactSimulationApp(t, storagetest.NewMemory())
	device.RepositoryDir = t.TempDir()
	loc, err := device.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	inputs := artifactInputs()
	inputs[0].Metadata.Name = inputs[1].Metadata.Name
	_, err = device.ArtifactApply(ctx, loc, inputs)
	artifactOK(t, err)
	name := inputs[1].Metadata.Name
	if _, err := device.ArtifactPull(ctx, loc, []string{name}); err == nil {
		t.Fatal("collision selected one of two outputs")
	}
	if _, err := os.Stat(filepath.Join(device.RepositoryDir, name)); !os.IsNotExist(err) {
		t.Fatal("wrote a colliding path")
	}
}

func TestArtifactSelectedCheckoutAndPartialSync(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	device := artifactSimulationApp(t, storagetest.NewMemory())
	device.RepositoryDir = t.TempDir()
	loc, err := device.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	inputs := artifactInputs()
	inputs[0].Metadata.Name = inputs[1].Metadata.Name
	_, err = device.ArtifactApply(ctx, loc, inputs)
	artifactOK(t, err)
	artifactOK(t, device.ArtifactCheckout(ctx, loc, inputs[0].ID, "first.bin"))
	if err := device.ArtifactCheckout(ctx, loc, inputs[1].ID, "FIRST.bin"); err == nil {
		t.Fatal("overlapping mappings")
	}
	artifactOK(t, device.ArtifactCheckout(ctx, loc, inputs[1].ID, "other.env"))
	artifactWrite(t, device, "other.env", []byte("B=two\n"))
	result, err := device.ArtifactSync(ctx, loc, []string{"unknown"})
	if err == nil || result.Sent.Commit == "" || len(result.Written) != 0 {
		t.Fatal(result, err)
	}
	var out bytes.Buffer
	artifactOK(t, device.ArtifactExportView(ctx, loc, inputs[1].ID, &out))
	if out.String() != "B=two\n" {
		t.Fatal("sync lost the successful publication")
	}
}

func TestArtifactPullRechecksReviewedVersions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	admin, peer := artifactSimulationApp(t, store), artifactSimulationApp(t, store)
	peer.RepositoryDir = t.TempDir()
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	enrollArtifactActor(t, admin, peer, loc)
	_, err = admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	plan, err := peer.PreviewArtifactPull(ctx, loc)
	artifactOK(t, err)
	if len(plan.Pending) != 2 {
		t.Fatal(plan.Pending)
	}
	if written, err := peer.ApplyArtifactPull(ctx, loc, plan, false); err != nil || len(written) != 0 {
		t.Fatal("unconfirmed file", written, err)
	}
	_, err = admin.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	if _, err := peer.ApplyArtifactPull(ctx, loc, plan, true); err == nil {
		t.Fatal("wrote versions that arrived during confirmation")
	}
	entries, err := os.ReadDir(peer.RepositoryDir)
	if err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
}
