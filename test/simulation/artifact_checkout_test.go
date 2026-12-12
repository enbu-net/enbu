package simulation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

// A second checkout on the same device shares the outbox and accepted
// workspace, but observes a version only when it actually takes its bytes.
func TestArtifactIndependentCheckouts(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"confirmed", "resume-push", "explicit-retry"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			checkIndependentCheckouts(t, mode)
		})
	}
}

func checkIndependentCheckouts(t *testing.T, mode string) {
	t.Helper()
	ctx := t.Context()
	remote := &Store{Store: storagetest.NewMemory(), Tape: NewTape(73, "two-checkouts")}
	device := artifactSimulationApp(t, remote)
	a, b := device.ForRepository(t.TempDir()), device.ForRepository(t.TempDir())
	loc, err := a.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	const path = "settings"
	artifactWrite(t, a, path, []byte("initial"))
	file, err := a.ArtifactTrack(ctx, loc, path, artifact.Metadata{})
	artifactOK(t, err)
	first, err := a.ArtifactPush(ctx, loc)
	artifactOK(t, err)
	before, err := b.ArtifactQuery(ctx, loc)
	artifactOK(t, err)
	if len(before.Files) != 0 {
		t.Fatal("second checkout inherited a path before pull")
	}
	_, err = b.ArtifactPull(ctx, loc, []string{path})
	artifactOK(t, err)
	checkCheckoutBase(t, b, loc, file.ID, first.Commit, "initial")

	artifactWrite(t, a, path, []byte("from A"))
	if mode != "confirmed" {
		remote.Arm(Fault{Method: "publish", At: 2, Mode: "after"})
	}
	update, err := a.ArtifactPush(ctx, loc)
	if mode == "confirmed" {
		artifactOK(t, err)
	} else {
		if !errors.Is(err, ErrOffline) || update.Outbox == "" || update.Commit == "" {
			t.Fatal("expected a pending Commit after the lost reply", err)
		}
		remote.Arm(Fault{})
		var retry app.ArtifactApplyResult
		if mode == "resume-push" {
			retry, err = b.ArtifactPush(ctx, loc)
		} else {
			retry, err = b.ArtifactRetry(ctx, loc, update.Outbox)
		}
		artifactOK(t, err)
		if retry.Commit != update.Commit {
			t.Fatal("retry created a different Commit")
		}
	}
	checkCheckoutBase(t, a, loc, file.ID, update.Commit, "from A")
	checkCheckoutBase(t, b, loc, file.ID, first.Commit, "initial")
	for _, checkout := range []*app.App{b, a} {
		unchanged, err := checkout.ArtifactPush(ctx, loc)
		artifactOK(t, err)
		if unchanged.Commit != "" || unchanged.Outbox != "" {
			t.Fatal("unchanged checkout republished stale bytes")
		}
	}
	artifactWrite(t, b, path, []byte("from B"))
	edit, err := b.ArtifactPush(ctx, loc)
	artifactOK(t, err)
	checkCheckoutBase(t, b, loc, file.ID, edit.Commit, "from B")
	checkCheckoutBase(t, a, loc, file.ID, update.Commit, "from A")
	// Confirm both live Commit IDs and their exported bytes, independent of order.
	conflict := pair{location: loc, id: file.ID}
	conflict.check(t, a, map[string]string{update.Commit: "from A", edit.Commit: "from B"})
}

func checkCheckoutBase(t *testing.T, checkout *app.App, loc app.ArtifactLocation, id artifact.ID, commit, content string) {
	t.Helper()
	view, err := checkout.ArtifactQuery(t.Context(), loc)
	artifactOK(t, err)
	if len(view.Outbox) != 0 || len(view.Files) != 1 {
		t.Fatal("unexpected outbox or checkout mapping", view.Outbox, view.Files)
	}
	file := view.Files[0]
	if file.ID != id || file.Path != "settings" || file.State != "unchanged" || len(file.Base) != 1 || file.Base[0] != artifactDigest(t, commit) {
		t.Fatalf("checkout %s has base %x (%s), want %s", checkout.RepositoryDir, file.Base, file.State, commit)
	}
	data, err := os.ReadFile(filepath.Join(checkout.RepositoryDir, file.Path))
	artifactOK(t, err)
	if string(data) != content {
		t.Fatalf("got %q in %s, want %q", data, checkout.RepositoryDir, content)
	}
}
