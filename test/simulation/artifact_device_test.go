package simulation

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactDeviceSettings(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	device := artifactSimulationApp(t, storagetest.NewMemory())
	device.RepoDetector = func(context.Context, string) (string, string, error) { return "Team", "Workspace", nil }
	repo := device.ForRepository(t.TempDir())
	where, err := repo.DefaultStorageURL(ctx)
	artifactOK(t, err)
	if where != "oci://ghcr.io/team/workspace-enbu" {
		t.Fatal(where)
	}
	loc, err := repo.InitArtifactRepository(ctx, filepath.Join(repo.RepositoryDir, app.ArtifactDescriptor), artifactFixtureURL)
	artifactOK(t, err)
	info, _, err := repo.CreateIdentity(ctx)
	artifactOK(t, err)
	reopened := device.ForRepository(repo.RepositoryDir)
	loaded, err := reopened.IdentityInfo(ctx)
	artifactOK(t, err)
	if loaded.DeviceID == "" || loaded.DeviceID != info.DeviceID || !reopened.DiagnoseIdentity(ctx).FallbackAvailable {
		t.Fatal("reopen lost device identity")
	}
	_, err = repo.ArtifactApply(ctx, loc, artifactInputs())
	artifactOK(t, err)
	env, err := repo.ArtifactRunEnvironment(ctx, loc, "settings")
	artifactOK(t, err)
	_, err = repo.RunNames(ctx, env, []string{"a"})
	artifactOK(t, err)
	names, err := reopened.RunNames(ctx, env, nil)
	artifactOK(t, err)
	if len(names) != 1 || !names["A"] {
		t.Fatal(names)
	}
}
