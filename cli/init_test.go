package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestGHCRAccessHint(t *testing.T) {
	t.Parallel()
	founded := &app.InitResult{Storage: "oci://ghcr.io/enbu-net/app-enbu", GHCROwner: "enbu-net", GHCRPackage: "app-enbu", Founded: true,
		GHCRSettingsURL: "https://github.com/orgs/enbu-net/packages/container/app-enbu/settings"}
	if hint := ghcrAccessHint(founded); !strings.Contains(hint, "app-enbu") || !strings.Contains(hint, "Inherit access from repository") || !strings.Contains(hint, founded.GHCRSettingsURL) {
		t.Fatalf("hint for a new GHCR workspace: %q", hint)
	}
	// Without a saved login the page is not guessed: the hint names the way there.
	unknown := &app.InitResult{Storage: founded.Storage, GHCROwner: "enbu-net", GHCRPackage: "app-enbu", Founded: true}
	if hint := ghcrAccessHint(unknown); !strings.Contains(hint, "GitHub → enbu-net → Packages → app-enbu") {
		t.Fatalf("hint without a settings page: %q", hint)
	}
	for _, result := range []*app.InitResult{
		{Storage: "oci://ghcr.io/enbu-net/app-enbu", GHCROwner: "enbu-net", GHCRPackage: "app-enbu"}, // joined, not founded
		{Storage: "oci://registry.example.com/team/app", Founded: true},                              // not GHCR
		{Storage: "s3://bucket/team", Founded: true},
	} {
		if hint := ghcrAccessHint(result); hint != "" {
			t.Errorf("%+v: unexpected hint %q", result, hint)
		}
	}
}

func TestInitWithoutGitDefaultsToSignedInGHCR(t *testing.T) {
	t.Parallel()
	a, _ := newSeededApp(t, nil)
	a.RepositoryDir = filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(a.RepositoryDir, 0700); err != nil {
		t.Fatal(err)
	}
	a.RepoDetector = noGitRepo{}
	a.Storage = storagetest.NewMemory()
	cmd := NewWithApp("test", a)
	var out strings.Builder
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"init"})
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadProjectFrom(a.RepositoryDir)
	if err != nil || cfg.Storage != "oci://ghcr.io/alice/project-enbu" {
		t.Fatalf("config %+v %v", cfg, err)
	}
	// The founder is told where to share the package and to add a second device.
	for _, want := range []string{"https://github.com/users/alice/packages/container/project-enbu/settings", secondDeviceHint} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("init output lacks %q:\n%s", want, out.String())
		}
	}
}

type noGitRepo struct{}

func (noGitRepo) LoadRepo(context.Context, string) (string, string, error) {
	return "", "", errors.New("no git")
}

// A flag typed on the command line wins over what enbu.toml says, also when
// it sets a value back to its default.
func TestInitKeepsExplicitStorageFlags(t *testing.T) {
	t.Parallel()
	a, _ := newSeededApp(t, nil)
	a.RepositoryDir = filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(a.RepositoryDir, 0700); err != nil {
		t.Fatal(err)
	}
	a.RepoDetector = noGitRepo{}
	a.Storage = storagetest.NewMemory()
	if err := config.SaveProjectTo(a.RepositoryDir, &config.ProjectConfig{
		Version:     "v1alpha3",
		WorkspaceID: "33333333-3333-4333-8333-333333333333",
		Storage:     "oci://registry.example.com/team/app?plain_http=true",
	}); err != nil {
		t.Fatal(err)
	}
	cmd := NewWithApp("test", a)
	cmd.SetOut(io.Discard)
	cmd.SetArgs([]string{"init", "--storage", "oci://registry.example.com/team/app"})
	if err := cmd.ExecuteContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadProjectFrom(a.RepositoryDir)
	if err != nil || cfg.Storage != "oci://registry.example.com/team/app" {
		t.Fatalf("config %+v %v", cfg.Storage, err)
	}
}
