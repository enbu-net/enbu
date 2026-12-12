package simulation

import (
	"bytes"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactRecoveryWorkingCopy(t *testing.T) {
	t.Parallel()
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{false: "confirmed", true: "lost-reply"}[lost], func(t *testing.T) {
			t.Parallel()
			checkRecoveryWorkingCopy(t, lost)
		})
	}
}

func checkRecoveryWorkingCopy(t *testing.T, lost bool) {
	t.Helper()
	ctx := t.Context()
	backend := storagetest.NewMemory()
	remote := &beforeCut{Store: backend}
	transport := &Store{Store: backend, Tape: NewTape(52, "working-copy")}
	admin, editor := artifactSimulationApp(t, remote), artifactSimulationApp(t, transport)
	admin.RepositoryDir, editor.RepositoryDir = t.TempDir(), t.TempDir()
	loc, err := admin.ArtifactInit(ctx, artifactFixtureURL)
	artifactOK(t, err)
	enrollArtifactActor(t, admin, editor, loc)
	const path = "settings"
	artifactWrite(t, admin, path, []byte("original"))
	f, err := admin.ArtifactTrack(ctx, loc, path, artifact.Metadata{})
	artifactOK(t, err)
	_, err = admin.ArtifactPush(ctx, loc)
	artifactOK(t, err)
	_, err = editor.ArtifactPull(ctx, loc, []string{path})
	artifactOK(t, err)
	artifactWrite(t, editor, path, []byte("late"))
	var late app.ArtifactApplyResult
	remote.action = func() error {
		if lost {
			transport.Arm(Fault{Method: "publish", At: 2, Mode: "after"})
		}
		late, err = editor.ArtifactPush(ctx, loc)
		if lost && errors.Is(err, ErrOffline) {
			transport.Arm(Fault{})
			return nil
		}
		if lost {
			t.Fatalf("expected lost reply, got %v", err)
		}
		return err
	}
	_, err = admin.ArtifactPreparePrune(ctx, loc)
	artifactOK(t, err)
	imported, err := admin.ArtifactRecover(ctx, loc, artifactDigest(t, late.Commit))
	artifactOK(t, err)
	unchanged, err := admin.ArtifactPush(ctx, loc)
	artifactOK(t, err)
	if unchanged.Commit != "" {
		t.Fatal("recovery acknowledged another device's edit as local")
	}
	checkArtifactPayload(t, admin, loc, f.ID, "late")
	artifactWrite(t, editor, path, []byte("newer"))
	if lost {
		retry, err := editor.ArtifactRetry(ctx, loc, late.Outbox)
		artifactOK(t, err)
		if retry.Commit != imported.Commit {
			t.Fatal("retry lost the replacement commit")
		}
	}
	_, err = editor.ArtifactPush(ctx, loc)
	artifactOK(t, err)
	checkArtifactPayload(t, admin, loc, f.ID, "newer")
}

func checkArtifactPayload(t *testing.T, a *app.App, loc app.ArtifactLocation, id artifact.ID, want string) {
	t.Helper()
	var dst bytes.Buffer
	artifactOK(t, a.ArtifactExportView(t.Context(), loc, id, &dst))
	if dst.String() != want {
		t.Fatalf("got %q, want %q", dst.String(), want)
	}
}
